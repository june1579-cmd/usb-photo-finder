//go:build !windows

package erase_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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

// bench 는 가짜 아이폰, 그 사진 목록, Windows 에 보이는 모습(fakephone.Explorer)을 묶은 것이다.
type bench struct {
	*fakephone.Explorer
	t       *testing.T
	phone   *apple.Phone
	lib     *library.Library
	refuses bool
	safe    func(*library.Item) bool
	lines   []string
}

func album() []fakephone.Shot {
	begin := time.Date(2025, 7, 20, 1, 2, 3, 0, time.UTC)
	var shots []fakephone.Shot
	for i := range 40 {
		s := fakephone.Shot{Dir: "100APPLE", Name: fmt.Sprintf("IMG_%04d.HEIC", i+1), Size: 1000 + i, Taken: begin.Add(time.Duration(i)*31*time.Hour + time.Duration(i)*7*time.Second), Zone: kst}
		switch i % 4 {
		case 1:
			s.Live = 500 + i
		case 2:
			s.Edited, s.Once = 600+i, i%8 == 2
		}
		if i%12 == 1 {
			s.Edited, s.Moving = 700+i, 800+i
		}
		shots = append(shots, s)
	}
	for i := range 3 { // 번호가 한 바퀴 돌아 이름이 같은 다른 사진
		s := shots[i]
		s.Dir, s.Size, s.Taken = "200APPLE", 9000+i, begin.AddDate(0, 0, 2).Add(time.Duration(i)*11*time.Hour+time.Duration(i+1)*101*time.Second)
		shots = append(shots, s)
	}
	return shots
}

// received 는 다른 앱에서 저장했거나 받은 것들이다. 실제 아이폰에 남아 있던 모양을 그대로 흉내 냈다.
func received() []fakephone.Shot {
	at := time.Date(2026, 7, 6, 3, 0, 0, 0, time.UTC)
	var shots []fakephone.Shot
	for i := range 36 {
		s := fakephone.Shot{Dir: "107APPLE", Name: fmt.Sprintf("IMG_%04d.JPG", 7800+i), Origin: fmt.Sprintf("%08x-0412-4cdd-b7f8.jpg", i*7), Size: 20000 + i, Taken: at.Add(time.Duration(i) * 37 * time.Minute), Zone: kst}
		s.Added = at.AddDate(0, 0, i/3).Add(47*time.Minute + 13*time.Second) // 여러 장이 한꺼번에 들어온다
		switch i % 6 {
		case 1: // 라이브 포토
			s.Live = 3000 + i
		case 2: // 다른 PC 에서 보낸 동영상. 찍을 때의 기록이 딸려 있다
			s.Name, s.Origin, s.Video = strings.Replace(s.Name, ".JPG", ".MOV", 1), fmt.Sprintf("C%04d 복사본.mov", i), true
			s.Edited, s.Size = 40000+i, 90000+i
		case 3: // 편집한 동영상
			s.Name, s.Origin, s.Video, s.Once = strings.Replace(s.Name, ".JPG", ".MP4", 1), fmt.Sprintf("C%04d & 바다.mp4", i), true, true
			s.Edited, s.Size = 50000+i, 80000+i
		}
		shots = append(shots, s)
	}
	return shots
}

func open(t *testing.T, shots []fakephone.Shot) *bench {
	t.Helper()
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
	b := &bench{Explorer: &fakephone.Explorer{Root: root, Shots: shots}, t: t, refuses: true, safe: func(*library.Item) bool { return true }}
	if b.phone, err = apple.Open(d[0]); err != nil {
		t.Fatal(err)
	}
	b.read()
	if len(b.lib.Items) != len(shots) {
		t.Fatal(len(b.lib.Items), len(shots))
	}
	wpd.Fake = b.Explorer
	t.Cleanup(func() { wpd.Fake = nil })
	return b
}

func (b *bench) read() {
	b.t.Helper()
	var err error
	if b.lib, err = library.Read(func() (*apple.AFC, error) { return b.phone.Files(5 * time.Second) }, b.t.TempDir(), nil, nil); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) run(items []*library.Item) (erase.Result, error) {
	return erase.Run(context.Background(), b.phone, b.lib.Items, items, b.safe, b.refuses, func(int, int, int) {}, func(f string, a ...any) {
		b.lines = append(b.lines, fmt.Sprintf(f, a...))
		b.t.Logf(f, a...)
	})
}

func (b *bench) exists(it *library.Item) bool {
	_, err := os.Stat(filepath.Join(b.Root, it.Files[0].Path))
	return err == nil
}

func (b *bench) pick(f func(*library.Item) bool) (out []*library.Item) {
	for _, it := range b.lib.Items {
		if f(it) {
			out = append(out, it)
		}
	}
	return out
}

func every(*library.Item) bool { return true }

// labels 는 꼬리표를 주는 세 가지 모양이다: 목록과 함께, 물으면, 주지 않음(옛 iOS).
var labels = map[string]func(*bench){
	"꼬리표가 함께 옴":   func(b *bench) { b.Tags, b.Ask = true, true },
	"꼬리표를 물어봄":    func(b *bench) { b.Ask = true },
	"꼬리표가 없는 iOS": func(*bench) {},
}

func TestErase(t *testing.T) {
	for label, tag := range labels {
		for name, set := range map[string]func(*bench){
			"원본 유지":          func(*bench) {},
			"형식을 바꾸는 설정":     func(b *bench) { b.Convert = true },
			"다른 시간대":         func(b *bench) { b.Shift = -9 * time.Hour },
			"바꾸는 설정, 다른 시간대": func(b *bench) { b.Convert, b.Shift = true, 5*time.Hour+30*time.Minute },
			"날짜 없음":          func(b *bench) { b.NoDate = true },
		} {
			t.Run(label+"/"+name, func(t *testing.T) {
				b := open(t, album())
				tag(b)
				set(b)
				want := map[string]bool{}
				var pick []*library.Item
				for i, it := range b.lib.Items {
					if i%2 == 0 {
						pick = append(pick, it)
						want[it.Key] = true
					}
				}
				r, err := b.run(pick)
				left := 0
				if b.Convert && !b.Ask { // 이름이 같은 사진이 또 있는데 크기로도 꼬리표로도 확인할 수 없으면 남겨 둔다
					for _, it := range pick {
						if it.Name <= "IMG_0003.HEIC" {
							left++
							want[it.Key] = false
						}
					}
				}
				if err != nil || len(r.Gone) != len(pick)-left || r.Count(erase.Unsure) != left || len(r.Kept) != left {
					t.Fatalf("%d/%d %+v %v", len(r.Gone), len(pick), r.Kept, err)
				}
				for _, it := range b.lib.Items {
					if b.exists(it) == want[it.Key] {
						t.Errorf("%s 남음=%v", it.Key, b.exists(it))
					}
				}
				if !b.Tags && b.Ask && !b.Convert && b.Asked > 40 { // 이 아이폰으로 찍은 것은 이름과 크기로 알 수 있어 일일이 묻지 않는다
					t.Errorf("꼬리표를 %d번이나 물음", b.Asked)
				}
			})
		}
	}
}

// 받은 사진은 부분마다 이름이 다르고, 찍은 시각이 아니라 들어온 시각으로 보인다. 꼬리표로 모든 부분을 찾아 지운다.
func TestReceived(t *testing.T) {
	for given, tag := range map[string]func(*bench){
		"함께 옴":      func(b *bench) { b.Tags = true },
		"군데군데 빠져 옴": func(b *bench) { b.Tags, b.Holes = true, true },
		"물어봄":       func(*bench) {},
	} {
		for _, convert := range []bool{false, true} {
			b := open(t, append(received(), album()...))
			b.Ask, b.Convert = true, convert
			tag(b)
			pick := b.pick(func(it *library.Item) bool { return it.Files[0].Size%5 != 0 })
			r, err := b.run(pick)
			if err != nil || len(r.Gone) != len(pick) || len(r.Kept) != 0 {
				t.Fatalf("꼬리표가 %s, 바꿈 %v: %d/%d %+v %v", given, convert, len(r.Gone), len(pick), r.Kept, err)
			}
			for _, it := range b.lib.Items {
				if b.exists(it) == slices.Contains(pick, it) {
					t.Errorf("%s 남음=%v", it.Key, b.exists(it))
				}
			}
		}
	}
}

// 꼬리표가 없는 아이폰에서 받은 것: 편집 기록이 누구의 것인지 분명할 때만 지운다. 모르는 채 일부만 지우지 않는다.
func TestReceivedUntagged(t *testing.T) {
	for _, apart := range []bool{true, false} {
		shots := received()
		for i := range shots {
			if apart { // 하나씩 따로 들어왔다. 아니면 셋씩 한꺼번에 들어와, 기록이 셋 가운데 누구의 것인지 알 수 없다
				shots[i].Added = shots[i].Added.Add(time.Duration(i) * 101 * time.Second)
			}
		}
		b := open(t, shots)
		seen := 0
		b.Walk(func(wpd.Object) { seen++ })
		r, err := b.run(b.lib.Items)
		left := 0
		b.Walk(func(wpd.Object) { left++ })
		if apart && (len(r.Gone) != len(shots) || left != 0) || !apart && (r.Count(erase.Unsure) != len(shots) || left != seen) || err != nil {
			t.Fatalf("따로 %v: %d/%d, 보이던 것 %d 남은 것 %d %+v %v", apart, len(r.Gone), len(shots), seen, left, r.Kept, err)
		}
	}
}

// 편집한 동영상에 첫 장면 그림이 딸려 있으면 아이폰은 다 지웠다고 하면서도 지우지 않는다.
func TestCovered(t *testing.T) {
	shots := append(received(), album()...)
	covers := 0
	for i := range shots {
		if shots[i].Video && i%2 == 0 {
			shots[i].Cover = 7000 + i
			covers++
		}
	}
	if !erase.Refuses("26.6", nil) || !erase.Refuses("17.6.1", nil) || erase.Refuses("27.0", nil) || erase.Refuses("15.8.3", nil) || erase.Refuses("", nil) {
		t.Error("iOS 판에 따른 짐작이 틀림")
	}
	b := open(t, shots) // 미리 알면 건드리지 않는다
	b.Tags, b.Ask = true, true
	r, err := b.run(b.lib.Items)
	if err != nil || len(r.Gone) != len(shots)-covers || r.Count(erase.Covered) != covers || len(r.Kept) != covers {
		t.Fatalf("%d %+v %v", len(r.Gone), r.Kept, err)
	}
	seen := 0
	b.Walk(func(o wpd.Object) {
		if o.Tag.File == "FullSizeRender.mov" {
			seen++
		}
	})
	if seen != covers {
		t.Errorf("건드리지 않아야 할 동영상이 목록에서 사라짐: %d/%d", seen, covers)
	}

	b = open(t, shots) // 새 iOS 에서는 하나를 지워 보고 안다
	b.Ask, b.refuses = true, false
	r, err = b.run(b.lib.Items)
	if err != nil || len(r.Gone) != len(shots)-covers || r.Count(erase.Covered) != covers || len(r.Kept) != covers {
		t.Fatalf("%d %+v %v", len(r.Gone), r.Kept, err)
	}

	b = open(t, shots) // 고쳐진 iOS 라면 모두 지운다
	b.Ask, b.refuses, b.Obeys = true, false, true
	if r, err = b.run(b.lib.Items); err != nil || len(r.Gone) != len(shots) || len(r.Kept) != 0 {
		t.Fatalf("%d %+v %v", len(r.Gone), r.Kept, err)
	}

	for i := range shots { // 다 지웠다고 적혀 있는데도 남아 있는 것이 있으면 해 보지 않아도 안다
		if shots[i].Cover > 0 {
			shots[i].Tried = 11
			break
		}
	}
	if b = open(t, shots); !erase.Refuses("27.0", b.lib.Items) {
		t.Error("남은 흔적으로 알아보지 못함")
	}
}

// 지난번에 일부만 지운 사진: 케이블을 다시 꽂기 전에는 보이지 않고, 다시 꽂으면 모든 부분이 보인다.
func TestHalfway(t *testing.T) {
	shots := received()
	shots[1].Tried, shots[3].Tried, shots[8].Tried = 1, 1, 1|8
	b := open(t, shots)
	b.Ask, b.Tags = true, true
	r, err := b.run(b.lib.Items)
	if err != nil || len(r.Gone) != len(shots) || len(r.Kept) != 0 {
		t.Fatalf("%d/%d %+v %v", len(r.Gone), len(shots), r.Kept, err)
	}

	shots[0].Tried, shots[0].Absent, shots[6].Absent = 1, true, true // 하나는 지우다 말아 숨었고, 하나는 처음부터 보여 주지 않는다
	b = open(t, shots)
	b.Ask, b.Tags = true, true
	r, err = b.run(b.lib.Items)
	if err != nil || len(r.Gone) != len(shots)-2 || r.Count(erase.Halfway) != 1 || r.Count(erase.Unlisted) != 1 {
		t.Fatalf("%d/%d %+v %v", len(r.Gone), len(shots), r.Kept, err)
	}
}

func TestUnsure(t *testing.T) { // 크기도 다르고 날짜도 꼬리표도 없으면 아무것도 지우지 않는다
	b := open(t, album())
	b.Convert, b.NoDate = true, true
	r, err := b.run(b.lib.Items)
	if err != nil || len(r.Gone) != 0 || r.Count(erase.Unsure) != 43 || len(b.Deleted) != 0 {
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
	for label, tag := range labels {
		for _, convert := range []bool{false, true} {
			for _, second := range []bool{false, true} { // 먼저 찍은 것만, 나중에 찍은 것만
				b := open(t, shots)
				tag(b)
				b.Convert = convert
				late := func(it *library.Item) bool { return strings.Contains(it.Files[0].Path, "200APPLE") }
				pick := b.pick(func(it *library.Item) bool { return late(it) == second })
				r, err := b.run(pick)
				if err != nil {
					t.Fatal(err)
				}
				if (!convert || b.Ask) && len(r.Gone) != len(pick) {
					t.Errorf("%s, 나중 것 %v: %d개 중 %d개만 지움", label, second, len(pick), len(r.Gone))
				}
				for _, it := range b.lib.Items {
					if late(it) != second && !b.exists(it) {
						t.Errorf("%s, 형식 바꿈 %v, 나중 것 %v: 고르지 않은 %s 를 지움", label, convert, second, it.Key)
					}
				}
			}
		}
	}
}

// 친구의 아이폰에서 받은 사진은 그 아이폰의 번호로 보인다. 내 사진의 번호와 겹쳐도 고른 것만 지운다.
func TestBorrowedNumbers(t *testing.T) {
	at := time.Date(2026, 5, 3, 1, 2, 3, 0, time.UTC)
	var shots []fakephone.Shot
	for i := range 12 {
		s := fakephone.Shot{Dir: "105APPLE", Name: fmt.Sprintf("IMG_%04d.HEIC", 5000+i), Size: 7000, Taken: at.Add(time.Duration(i) * time.Hour), Zone: kst}
		if i%2 == 1 { // 바로 앞 사진과 번호도 크기도 같아 보인다
			s.Origin = fmt.Sprintf("IMG_%04d.HEIC", 5000+i-1)
		}
		shots = append(shots, s)
	}
	for _, given := range []bool{true, false} {
		for _, odd := range []bool{true, false} {
			b := open(t, shots)
			b.Ask, b.Tags = true, given
			pick := b.pick(func(it *library.Item) bool { return (it.Alias != "") == odd })
			r, err := b.run(pick)
			if err != nil || len(r.Gone) != 6 {
				t.Fatalf("%d %+v %v", len(r.Gone), r.Kept, err)
			}
			for _, it := range b.lib.Items {
				if b.exists(it) == slices.Contains(pick, it) {
					t.Errorf("받은 것 %v: %s 남음=%v", odd, it.Key, b.exists(it))
				}
			}
		}
	}
}

// 편집한 모습을 복사해 두지 못한 사진은 지우지 않는다. 지우면 편집한 것이 사라진다.
func TestUncopiedEdit(t *testing.T) {
	for label, tag := range labels {
		b := open(t, album())
		tag(b)
		var pick []*library.Item
		edited := 0
		for _, it := range b.lib.Items {
			if it.Edited {
				edited++
			}
			c := *it
			c.Edited, c.Files = false, nil
			for _, f := range it.Files { // PhotoData 를 볼 수 없어 편집본이 있는 줄 모르는 경우
				if f.Role != library.Edited && f.Role != library.EditedVideo {
					c.Files = append(c.Files, f)
				}
			}
			pick = append(pick, &c)
		}
		all := b.lib.Items
		b.lib.Items = pick
		r, err := b.run(pick)
		if err != nil || edited == 0 || r.Count(erase.Uncopied) != edited || len(r.Gone) != len(pick)-edited {
			t.Fatalf("%s: 편집 %d, 지움 %d/%d, %+v %v", label, edited, len(r.Gone), len(pick), r.Kept, err)
		}
		for _, it := range all {
			if b.exists(it) != it.Edited {
				t.Errorf("%s: %s 남음=%v 편집=%v", label, it.Key, b.exists(it), it.Edited)
			}
		}
	}
}

func TestMixedTwins(t *testing.T) { // 이름이 같은 두 사진이 한 폴더에 섞여 보이면 꼬리표 없이는 둘 다 남겨 둔다
	b := open(t, album())
	b.Merge = true
	r, err := b.run(b.lib.Items)
	if err != nil || len(r.Gone) != 37 || r.Count(erase.Unsure) != 6 {
		t.Fatalf("%d %+v %v", len(r.Gone), r.Kept, err)
	}
	b = open(t, album())
	b.Merge, b.Ask = true, true
	if r, err = b.run(b.lib.Items); err != nil || len(r.Gone) != 43 {
		t.Fatalf("%d %+v %v", len(r.Gone), r.Kept, err)
	}
}

func TestSafeguards(t *testing.T) {
	b := open(t, album())
	b.Ask = true
	hidden := *b.lib.Items[30] // 편집한 결과를 볼 수 없던 사진
	hidden.Unseen = true
	if r, err := b.run([]*library.Item{&hidden}); err != nil || r.Count(erase.Uncopied) != 1 || len(r.Gone) != 0 || !b.exists(&hidden) {
		t.Fatalf("%+v %v", r, err)
	}
	bad := b.lib.Items[7]
	b.safe = func(it *library.Item) bool { return it != bad } // 드라이브의 복사본이 사라짐
	r, err := b.run(b.lib.Items[:10])
	if err != nil || len(r.Gone) != 9 || r.Count(erase.NoCopy) != 1 || !b.exists(bad) {
		t.Fatalf("%d %+v %v", len(r.Gone), r.Kept, err)
	}
	b.Stubborn = "IMG_0020"
	r, err = b.run(b.lib.Items[15:25])
	if err != nil || r.Count(erase.Refused) != 1 || len(r.Gone) != 9 {
		t.Fatalf("%d %+v %v", len(r.Gone), r.Kept, err)
	}
	if !slices.ContainsFunc(b.lines, func(s string) bool { return strings.Contains(s, "남아 있음") && strings.Contains(s, "IMG_0020") }) {
		t.Error("남은 까닭을 기록하지 않음")
	}
}

func TestRefused(t *testing.T) {
	for want, set := range map[erase.Reason]func(*bench){
		erase.NotAllowed: func(b *bench) { b.Refuse = true },
		"denied2":        func(b *bench) { b.Fixed = true },
		erase.Hidden:     func(b *bench) { b.Empty = true },
	} {
		b := open(t, album())
		set(b)
		_, err := b.run(b.lib.Items)
		var e *erase.Error
		if !errors.As(err, &e) || !strings.HasPrefix(string(want), string(e.Reason)) || len(b.Deleted) != 0 {
			t.Errorf("%s: %v", want, err)
		}
	}
	b := open(t, album())
	wpd.Fake = nil
	_, err := b.run(b.lib.Items)
	var e *erase.Error
	if !errors.As(err, &e) || e.Reason != erase.NoDevice {
		t.Error(err)
	}
}

// 꼬리표가 없는 옛 iOS 에서도 크기와 들어온 시각이 맞으면 지운다. 똑같은 사진이 여럿이면 모두 고르지 않은 한 남겨 둔다.
func TestStrangeNames(t *testing.T) {
	at := time.Date(2025, 12, 2, 2, 0, 0, 0, time.UTC)
	var shots []fakephone.Shot
	for i := range 30 {
		s := fakephone.Shot{Dir: "100APPLE", Name: fmt.Sprintf("IMG_%04d.JPG", i+130), Size: 2000 + i, Taken: at.Add(time.Duration(i) * 13 * time.Minute), Zone: kst}
		if i%2 == 0 {
			s.Origin, s.Added = fmt.Sprintf("KakaoTalk_%d.jpg", i), at.AddDate(0, 3, i)
		}
		if i%6 == 3 {
			s.Edited = 900 + i
		}
		shots = append(shots, s)
	}
	shots = append(shots, shots[4], shots[4]) // 같은 사진을 두 번 더 저장했다
	shots[30].Name, shots[31].Name = "IMG_0400.JPG", "IMG_0401.JPG"
	b := open(t, shots)
	pick := b.pick(func(it *library.Item) bool { return it.Name < "IMG_0150" || it.Name == "IMG_0400.JPG" }) // 똑같은 셋 가운데 둘만 고름
	r, err := b.run(pick)
	if err != nil || len(r.Gone) != len(pick)-2 || r.Count(erase.Unsure) != 2 {
		t.Fatalf("%d/%d %+v %v", len(r.Gone), len(pick), r.Kept, err)
	}
	for _, it := range b.lib.Items {
		if want := it.Name >= "IMG_0150" || it.Name == "IMG_0134.JPG"; b.exists(it) != want {
			t.Errorf("%s 남음=%v", it.Key, b.exists(it))
		}
	}
	b.lib.Items = b.pick(b.exists)
	if r, err = b.run(b.lib.Items); err != nil || len(r.Gone) != len(b.lib.Items) { // 셋을 모두 고르면 어느 것이 어느 것이든 상관없다
		t.Fatalf("%d/%d %+v %v", len(r.Gone), len(b.lib.Items), r.Kept, err)
	}
	if r, err = b.run(nil); len(r.Gone) != 0 || err != nil {
		t.Error(r, err)
	}
}
