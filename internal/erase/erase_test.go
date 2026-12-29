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
	strange bool              // 받은 사진은 다른 이름(XTGC3785.JPG)으로, 받은 달의 폴더에 보인다
	twice   bool              // 편집한 사진에 편집 기록이 둘 딸린다(IMG_0001.AAE, IMG_O0001.AAE)
	rule    string            // 그런 사진을 지우는 규칙: last(원본을 맨 나중에 지워야 사라짐), never(사라지지 않음)
	hidden  map[string]bool   // Windows 에 보이지 않게 된 것
	names   map[string]string // 번호 → 보이는 이름
	deleted []string
	paths   map[string]*library.Item
}

func (v *view) Walk(each func(wpd.Object)) {
	v.paths, v.names = map[string]*library.Item{}, map[string]string{}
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
			if v.strange && it.Alias != "" {
				folder = it.Added.UTC().Add(9*time.Hour).Format("200601") + "__"
				num := fmt.Sprintf("%04d", 3000+n)
				if f.Role == library.Original {
					v.names[it.Key] = num
				}
				name = "XTGC" + v.names[it.Key] + filepath.Ext(name)
				if f.Role == library.Edited {
					name = "XTGCE" + v.names[it.Key] + filepath.Ext(name)
				}
			}
			if v.convert && strings.HasSuffix(name, ".HEIC") {
				name, size = strings.TrimSuffix(name, ".HEIC")+".JPG", size*2+7
			}
			n++
			o := wpd.Object{ID: fmt.Sprintf("o%X", n), Folder: folder, Name: name, Size: size, Created: it.Wall.Add(v.shift), CanDelete: !v.fixed}
			if v.noDate {
				o.Created = time.Time{}
			}
			show := func(o wpd.Object) {
				if v.hidden[o.Folder+o.Name] {
					return
				}
				v.paths[o.ID], v.names[o.ID] = it, o.Folder+o.Name
				each(o)
			}
			show(o)
			if f.Role == library.Edited && v.twice {
				for _, mark := range []string{"", "O"} {
					n++
					note := o
					stem := strings.TrimSuffix(o.Name, filepath.Ext(o.Name))
					note.ID, note.Size, note.Name = fmt.Sprintf("o%X", n), 1006, stem[:4]+mark+stem[5:]+".AAE"
					show(note)
				}
			}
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
		if v.twice && it.Edited { // 진짜 아이폰에서 본 모습: 원본은 목록에서 사라지지만 사진 앱에는 그대로 남는다
			if v.hidden == nil {
				v.hidden = map[string]bool{}
			}
			original := strings.HasSuffix(v.names[id], filepath.Ext(it.Files[0].Path)) && !strings.Contains(v.names[id], "IMG_E")
			if v.hidden[v.names[id]] = true; !original {
				continue
			}
			left := 0
			for o, x := range v.paths {
				if x == it && !v.hidden[v.names[o]] {
					left++
				}
			}
			if v.rule == "never" || left > 0 {
				continue
			}
		}
		for _, f := range it.Files {
			os.Remove(filepath.Join(v.root, f.Path))
		}
		v.deleted = append(v.deleted, it.Key)
	}
	return out
}

func setup(t *testing.T) (*view, *apple.Phone) {
	return open(t, album())
}

func album() []fakephone.Shot {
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
	return shots
}

func open(t *testing.T, shots []fakephone.Shot) (*view, *apple.Phone) {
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
	if err != nil || len(lib.Items) != len(shots) {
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

// 번호가 한 바퀴 돌았거나 처음부터 다시 매겨져, 같은 달에 번호가 같고 종류만 다른 사진이 있을 때 고른 것만 지운다.
func TestSameNumberOtherKind(t *testing.T) {
	at := time.Date(2026, 12, 3, 1, 2, 3, 0, time.UTC)
	shots := []fakephone.Shot{
		{Dir: "100APPLE", Name: "IMG_0500.HEIC", Size: 5000, Live: 700, Edited: 900, Taken: at, Zone: kst},
		{Dir: "200APPLE", Name: "IMG_0500.PNG", Size: 4000, Screen: true, Taken: at.Add(50 * time.Hour), Zone: kst},
		{Dir: "100APPLE", Name: "IMG_0600.HEIC", Size: 5100, Taken: at.Add(time.Hour), Zone: kst},
		{Dir: "200APPLE", Name: "IMG_0600.MOV", Size: 8000, Video: true, Seconds: 3, Taken: at.Add(51 * time.Hour), Zone: kst},
		{Dir: "100APPLE", Name: "IMG_0700.HEIC", Size: 5200, Taken: at.Add(2 * time.Hour), Zone: kst},
	}
	for _, convert := range []bool{false, true} {
		for _, second := range []bool{false, true} { // 먼저 찍은 것만, 나중에 찍은 것만
			v, p := open(t, shots)
			v.convert = convert
			var pick []*library.Item
			for _, it := range v.lib.Items {
				if strings.Contains(it.Files[0].Path, "200APPLE") == second {
					pick = append(pick, it)
				}
			}
			r, err := run(t, v, p, pick, nil)
			if err != nil {
				t.Fatal(err)
			}
			if want := len(pick); !convert && len(r.Gone) != want {
				t.Errorf("나중 것 %v: %d개 중 %d개만 지움", second, want, len(r.Gone))
			}
			for _, it := range v.lib.Items {
				if strings.Contains(it.Files[0].Path, "200APPLE") != second && !v.exists(it) {
					t.Errorf("형식 바꿈 %v, 나중 것 %v: 고르지 않은 %s 를 지움", convert, second, it.Key)
				}
			}
		}
	}
}

// 편집한 모습을 복사해 두지 못한 사진은 지우지 않는다. 지우면 편집한 것이 사라진다.
func TestUncopiedEdit(t *testing.T) {
	v, p := setup(t)
	var pick []*library.Item
	edited := 0
	for _, it := range v.lib.Items {
		if it.Edited {
			edited++
		}
		c := *it
		c.Edited, c.Files = false, nil
		for _, f := range it.Files { // PhotoData 를 볼 수 없어 편집본이 있는 줄 모르는 경우
			if f.Role != library.Edited {
				c.Files = append(c.Files, f)
			}
		}
		pick = append(pick, &c)
	}
	safe := func(*library.Item) bool { return true }
	r, err := erase.Run(context.Background(), p, pick, pick, safe, func(int, int, int) {}, t.Logf)
	if err != nil || edited == 0 || r.Uncopied != edited || len(r.Gone) != len(pick)-edited {
		t.Fatalf("편집 %d, 남겨 둠 %d, 지움 %d/%d, 모름 %d %v", edited, r.Uncopied, len(r.Gone), len(pick), r.Unmatched, err)
	}
	for _, it := range v.lib.Items {
		if v.exists(it) != it.Edited {
			t.Errorf("%s 남음=%v 편집=%v", it.Key, v.exists(it), it.Edited)
		}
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
	hidden := *v.lib.Items[30] // 편집한 결과를 볼 수 없던 사진
	hidden.Unseen = true
	if r, err := run(t, v, p, []*library.Item{&hidden}, nil); err != nil || r.Uncopied != 1 || len(r.Gone) != 0 || !v.exists(&hidden) {
		t.Fatalf("%+v %v", r, err)
	}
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

// 실제 아이폰(iOS 26)에서 본 일: 편집 기록이 둘 딸린 사진은 원본부터 지우면 사진 앱에 그대로 남는다.
func TestEditedTwice(t *testing.T) {
	for rule, want := range map[string]bool{"last": true, "never": false} {
		v, p := setup(t)
		v.twice, v.rule = true, rule
		edited := 0
		for _, it := range v.lib.Items {
			if it.Edited {
				edited++
			}
		}
		r, err := run(t, v, p, v.lib.Items, nil)
		if want && (err != nil || len(r.Gone) != len(v.lib.Items) || r.Refused != 0 || r.Edited != 0) {
			t.Fatalf("%d/%d 거절 %d 편집 %d %v", len(r.Gone), len(v.lib.Items), r.Refused, r.Edited, err)
		}
		if !want && (err != nil || len(r.Gone) != len(v.lib.Items)-edited || r.Refused != edited || r.Edited != edited) {
			t.Fatalf("%d/%d 거절 %d 편집 %d/%d %v", len(r.Gone), len(v.lib.Items), r.Refused, r.Edited, edited, err)
		}
	}
}

// 다른 앱에서 저장했거나 받은 사진은 Windows 에 다른 이름으로, 찍은 달이 아닌 폴더에 보이기도 한다.
func TestStrangeNames(t *testing.T) {
	at := time.Date(2025, 12, 2, 2, 0, 0, 0, time.UTC)
	var shots []fakephone.Shot
	for i := range 30 {
		s := fakephone.Shot{Dir: "100APPLE", Name: fmt.Sprintf("IMG_%04d.JPG", i+130), Size: 2000 + i, Taken: at.Add(time.Duration(i) * 13 * time.Minute), Zone: kst}
		if i%2 == 0 {
			s.Origin, s.Added = fmt.Sprintf("KakaoTalk_%d.jpg", i), at.AddDate(0, 3, i)
		}
		if i%6 == 2 {
			s.Edited = 900 + i
		}
		shots = append(shots, s)
	}
	shots = append(shots, shots[4], shots[4]) // 같은 사진을 두 번 더 저장했다
	shots[30].Name, shots[31].Name = "IMG_0400.JPG", "IMG_0401.JPG"
	v, p := open(t, shots)
	v.strange = true
	var pick []*library.Item
	for _, it := range v.lib.Items {
		if it.Name < "IMG_0150" || it.Name == "IMG_0400.JPG" { // 똑같은 셋 가운데 둘만 고름
			pick = append(pick, it)
		}
	}
	r, err := run(t, v, p, pick, nil)
	if err != nil || len(r.Gone) != len(pick)-2 || r.Unmatched != 2 {
		t.Fatalf("%d/%d %d %v", len(r.Gone), len(pick), r.Unmatched, err)
	}
	for _, it := range v.lib.Items {
		want := it.Name >= "IMG_0150" || it.Name == "IMG_0134.JPG"
		if v.exists(it) != want {
			t.Errorf("%s 남음=%v", it.Key, v.exists(it))
		}
	}
	if r, err = run(t, v, p, v.lib.Items[:0:0], nil); len(r.Gone) != 0 {
		t.Error(r, err)
	}
	var rest []*library.Item
	for _, it := range v.lib.Items {
		if v.exists(it) {
			rest = append(rest, it)
		}
	}
	v.lib.Items = rest
	if r, err = run(t, v, p, rest, nil); err != nil || len(r.Gone) != len(rest) { // 셋을 모두 고르면 어느 것이 어느 것이든 상관없다
		t.Fatalf("%d/%d %d %v", len(r.Gone), len(rest), r.Unmatched, err)
	}
}
