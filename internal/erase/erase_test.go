//go:build !windows

package erase_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"movebox/internal/apple"
	"movebox/internal/erase"
	"movebox/internal/fakephone"
	"movebox/internal/library"
	"movebox/internal/wpd"
)

const kst = 9 * 3600

// view 는 가짜 아이폰의 폴더를 Windows 탐색기에 보이는 모습(202508__\IMG_0001.HEIC)으로 내놓고, 지우라고 하면 사진 앱처럼 딸린 파일까지 치운다.
type view struct {
	root    string
	lib     *library.Library
	convert bool // '자동' 설정: 형식을 바꿔 보내므로 이름과 크기가 달라 보인다
	noDate  bool
	shift   time.Duration
	refuse  bool
	fixed   bool // 지울 수 없다고 표시
	empty   bool
	merge   bool // 이름이 같은 다른 사진을 한 폴더에 섞어 보여 준다
	skip    string
	deleted []string
	paths   map[string]*library.Item
}

func (v *view) Walk(each func(wpd.Object)) {
	v.paths = map[string]*library.Item{}
	if v.empty {
		return
	}
	n := 0
	used := map[string]string{}
	for _, it := range v.lib.Items {
		folder := it.Wall.Format("200601") + "__"
		if k := used[folder+it.Name]; k != "" && !v.merge { // 진짜 아이폰은 이름이 겹치면 202507_a 처럼 폴더를 나눈다
			folder = it.Wall.Format("200601") + "_a"
		}
		used[folder+it.Name] = it.Key
		for _, f := range it.Files {
			if _, err := os.Stat(filepath.Join(v.root, f.Path)); err != nil {
				continue
			}
			name := filepath.Base(f.Path)
			if f.Role == library.Edited {
				name = strings.Replace(it.Name, "IMG_", "IMG_E", 1)
			}
			size := f.Size
			if v.convert && strings.HasSuffix(name, ".HEIC") {
				name, size = strings.TrimSuffix(name, ".HEIC")+".JPG", size*2+7
			}
			n++
			o := wpd.Object{ID: fmt.Sprintf("o%X", n), Folder: folder, Name: name, Size: size, Created: it.Wall.Add(v.shift), CanDelete: !v.fixed}
			if v.noDate {
				o.Created = time.Time{}
			}
			v.paths[o.ID] = it
			each(o)
		}
	}
}

func (v *view) Delete(ids []string) []error {
	out := make([]error, len(ids))
	for i, id := range ids {
		it := v.paths[id]
		if v.refuse {
			out[i] = wpd.AccessDenied
			continue
		}
		if v.skip != "" && strings.Contains(it.Name, v.skip) {
			continue // 지웠다고 하지만 그대로 있음
		}
		if _, err := os.Stat(filepath.Join(v.root, it.Files[0].Path)); err != nil {
			out[i] = wpd.NotFound // 원본과 함께 이미 사라졌다
			continue
		}
		for _, f := range it.Files {
			os.Remove(filepath.Join(v.root, f.Path))
		}
		v.deleted = append(v.deleted, it.Key)
	}
	return out
}

func setup(t *testing.T) (*view, *apple.Phone) {
	begin := time.Date(2025, 7, 20, 1, 2, 3, 0, time.UTC)
	var shots []fakephone.Shot
	for i := 0; i < 40; i++ {
		s := fakephone.Shot{Dir: "100APPLE", Name: fmt.Sprintf("IMG_%04d.HEIC", i+1), Size: 1000 + i, Taken: begin.Add(time.Duration(i)*31*time.Hour + time.Duration(i)*7*time.Second), Zone: kst}
		if i%4 == 1 {
			s.Live = 500
		}
		if i%4 == 2 {
			s.Edited = 600
		}
		shots = append(shots, s)
	}
	for i := 0; i < 3; i++ { // 번호가 한 바퀴 돌아 이름이 같은 다른 사진
		s := shots[i]
		s.Dir, s.Size, s.Taken = "200APPLE", 9000+i, begin.AddDate(0, 0, 2).Add(time.Duration(i)*11*time.Hour+time.Duration(i+1)*101*time.Second)
		shots = append(shots, s)
	}
	root := t.TempDir()
	if err := fakephone.Build(root, shots, true); err != nil {
		t.Fatal(err)
	}
	fake, err := fakephone.Start(root, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fake.Close)
	t.Setenv("USBMUXD_SOCKET_ADDRESS", fake.Address())
	d, _ := apple.Devices()
	p, err := apple.Open(d[0])
	if err != nil {
		t.Fatal(err)
	}
	a, err := p.Files(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	lib, err := library.Read(a, t.TempDir(), nil)
	if err != nil || len(lib.Items) != 43 {
		t.Fatal(err, len(lib.Items))
	}
	v := &view{root: root, lib: lib}
	wpd.Fake = v
	t.Cleanup(func() { wpd.Fake = nil })
	return v, p
}

func run(t *testing.T, v *view, p *apple.Phone, items []*library.Item, safe func(*library.Item) bool) (erase.Result, error) {
	if safe == nil {
		safe = func(*library.Item) bool { return true }
	}
	return erase.Run(context.Background(), p, v.lib.Items, items, safe, func(int, int, int) {}, t.Logf)
}

func (v *view) exists(it *library.Item) bool {
	_, err := os.Stat(filepath.Join(v.root, it.Files[0].Path))
	return err == nil
}

func TestErase(t *testing.T) {
	for name, set := range map[string]func(*view){
		"원본 유지":          func(*view) {},
		"형식을 바꾸는 설정":     func(v *view) { v.convert = true },
		"다른 시간대":         func(v *view) { v.shift = -9 * time.Hour },
		"바꾸는 설정, 다른 시간대": func(v *view) { v.convert, v.shift = true, 5*time.Hour+30*time.Minute },
		"날짜 없음":          func(v *view) { v.noDate = true },
	} {
		t.Run(name, func(t *testing.T) {
			v, p := setup(t)
			set(v)
			var pick []*library.Item
			want := map[string]bool{}
			for i, it := range v.lib.Items {
				if i%2 == 0 {
					pick = append(pick, it)
					want[it.Key] = true
				}
			}
			r, err := run(t, v, p, pick, nil)
			unsure := 0
			if v.convert { // 이름이 같은 사진이 또 있는데 크기로 확인할 수 없으면 남겨 둔다
				for _, it := range pick {
					if it.Name <= "IMG_0003.HEIC" {
						unsure++
						want[it.Key] = false
					}
				}
			}
			if err != nil || len(r.Gone) != len(pick)-unsure || r.Refused != 0 || r.Unmatched != unsure {
				t.Fatalf("%d/%d %d %d %v", len(r.Gone), len(pick), r.Refused, r.Unmatched, err)
			}
			for _, it := range v.lib.Items {
				if v.exists(it) == want[it.Key] {
					t.Errorf("%s 남음=%v", it.Key, v.exists(it))
				}
			}
		})
	}
}

func TestUnsure(t *testing.T) { // 크기도 다르고 날짜도 모르면 아무것도 지우지 않는다
	v, p := setup(t)
	v.convert, v.noDate = true, true
	r, err := run(t, v, p, v.lib.Items, nil)
	if err != nil || len(r.Gone) != 0 || r.Unmatched != 43 || len(v.deleted) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestMixedTwins(t *testing.T) { // 이름이 같은 두 사진이 한 폴더에 섞여 보이면 둘 다 남겨 둔다
	v, p := setup(t)
	v.merge = true
	r, err := run(t, v, p, v.lib.Items, nil)
	if err != nil || len(r.Gone) != 37 || r.Unmatched != 6 {
		t.Fatalf("%d %d %v", len(r.Gone), r.Unmatched, err)
	}
}

func TestSafeguards(t *testing.T) {
	v, p := setup(t)
	bad := v.lib.Items[7]
	r, err := run(t, v, p, v.lib.Items[:10], func(it *library.Item) bool { return it != bad }) // 외장하드의 복사본이 사라짐
	if err != nil || len(r.Gone) != 9 || r.Unmatched != 1 || !v.exists(bad) {
		t.Fatalf("%d %+v %v", len(r.Gone), r.Unmatched, err)
	}
	v.skip = "IMG_0020"
	r, err = run(t, v, p, v.lib.Items[15:25], nil)
	if err != nil || r.Refused != 1 || len(r.Gone) != 9 {
		t.Fatalf("%d %d %v", len(r.Gone), r.Refused, err)
	}
}

func TestRefused(t *testing.T) {
	for want, set := range map[erase.Reason]func(*view){
		erase.NotAllowed: func(v *view) { v.refuse = true },
		"denied2":        func(v *view) { v.fixed = true },
		erase.Hidden:     func(v *view) { v.empty = true },
	} {
		v, p := setup(t)
		set(v)
		_, err := run(t, v, p, v.lib.Items, nil)
		var e *erase.Error
		if !errors.As(err, &e) || !strings.HasPrefix(string(want), string(e.Reason)) || len(v.deleted) != 0 {
			t.Errorf("%s: %v", want, err)
		}
	}
	v, p := setup(t)
	wpd.Fake = nil
	_, err := run(t, v, p, v.lib.Items, nil)
	var e *erase.Error
	if !errors.As(err, &e) || e.Reason != erase.NoDevice {
		t.Error(err)
	}
}
