//go:build !windows

package android

import (
	"bytes"
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"movebox/internal/erase"
	"movebox/internal/fakegalaxy"
	"movebox/internal/library"
	"movebox/internal/mover"
	"movebox/internal/phone"
	"movebox/internal/wpd"
)

func plug(t *testing.T, n int) (*fakegalaxy.Session, *Phone, *library.Library) {
	t.Helper()
	root := t.TempDir()
	if err := fakegalaxy.Fill(root, n, 6); err != nil {
		t.Fatal(err)
	}
	return attach(t, root)
}

func attach(t *testing.T, root string) (*fakegalaxy.Session, *Phone, *library.Library) {
	t.Helper()
	g, err := fakegalaxy.New(root)
	if err != nil {
		t.Fatal(err)
	}
	s := fakegalaxy.NewSession(g)
	wpd.Handsets = []wpd.Handset{s}
	t.Cleanup(func() { wpd.Handsets = nil })
	p, lib := reopen(t)
	return s, p, lib
}

func reopen(t *testing.T) (*Phone, *library.Library) {
	t.Helper()
	d, _ := wpd.Devices()
	p, err := Open(d[0])
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	lib, err := p.Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	return p, lib
}

func TestList(t *testing.T) {
	_, p, lib := plug(t, 300)
	if len(lib.Items) != 300 || p.Kind != phone.Galaxy || p.Name != "바다의 S24" || p.Model != "SM-S921N" {
		t.Fatal(len(lib.Items), p.Kind, p.Name, p.Model)
	}
	videos, shots, cards, last := 0, 0, 0, time.Time{}
	for _, it := range lib.Items {
		f := it.Files[0]
		if low := strings.ToLower(f.Path); strings.Contains(low, "숨긴") || strings.Contains(low, "/.") || strings.Contains(low, "music") || strings.Contains(low, "빈 파일") || strings.HasSuffix(low, ".pdf") {
			t.Errorf("목록에 나오면 안 됨: %s", f.Path)
		}
		if it.Video {
			videos++
		}
		if it.Shot {
			shots++
		}
		if strings.HasPrefix(f.Path, "/card/") {
			cards++
		}
		if it.Wall.Before(last) {
			t.Error("찍은 순서가 아님")
		}
		if last = it.Wall; it.Wall.Year() != 2026 || !it.Taken.Equal(instant(it.Wall)) {
			t.Error(it.Key, it.Wall, it.Taken)
		}
		if m := it.Files[0].MTime; m.Sub(it.Taken).Abs() > time.Second {
			t.Errorf("%s 이름의 시각 %v, 파일의 시각 %v", it.Key, it.Taken, m)
		}
	}
	if videos < 10 || shots < 5 || cards < 2 {
		t.Error(videos, shots, cards)
	}
	if total, free, err := p.Space(); err != nil || total != 512e9 || free != 62e9 {
		t.Error(total, free, err)
	}
}

func TestPairsAndPictures(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "내부 저장공간", "DCIM", "Camera")
	_ = os.MkdirAll(dir, 0o755)
	at := time.Date(2026, 5, 6, 7, 8, 9, 0, time.Local)
	photo := fakegalaxy.Photo(image.NewRGBA(image.Rect(0, 0, 160, 120)), 6)
	for _, n := range []string{"20260506_070809.jpg", "20260506_070809.dng", "20260506_070810.dng", "20260506_070809.mp4", "DSC_0001.JPG"} {
		_ = os.WriteFile(filepath.Join(dir, n), photo, 0o644)
		_ = os.Chtimes(filepath.Join(dir, n), at, at)
	}
	_, p, lib := attach(t, root)
	if len(lib.Items) != 4 {
		t.Fatal(len(lib.Items))
	}
	for _, it := range lib.Items {
		want := 1
		if it.Name == "20260506_070809.jpg" {
			want = 2 // RAW 가 함께 간다
		}
		if len(it.Files) != want || want == 2 && it.Files[1].Role != library.Raw {
			t.Error(it.Name, it.Files)
		}
		if it.Name == "DSC_0001.JPG" && !it.Taken.Equal(at) {
			t.Error("이름에 날짜가 없으면 파일의 시각을 쓴다", it.Taken)
		}
		b, kind, err := p.Picture(it)
		if strings.HasSuffix(strings.ToLower(it.Name), ".jpg") && (err != nil || kind != "image/jpeg" || !bytes.Contains(b[:40], []byte("Exif"))) {
			t.Error(it.Name, err, kind)
		}
	}
}

func TestMoveAndErase(t *testing.T) {
	s, p, lib := plug(t, 120)
	disk := filepath.Join(t.TempDir(), "갤럭시 사진")
	cut := 10
	run := func() (mover.Result, error) {
		m := mover.New(p, mover.OpenLedger(disk, p.Key()), mover.Options{Root: disk, Log: t.Logf})
		m.OnItem = func(*library.Item) {
			if cut--; cut == 0 { // 옮기다가 케이블이 빠진다
				s.Plug(false)
			}
		}
		return m.Run(context.Background(), lib.Items)
	}
	r, err := run()
	if phone.CodeOf(err) != phone.Unplugged || r.Items < 10 || r.Items == 120 {
		t.Fatal(r.Items, err)
	}
	first := r.Items
	if _, err = p.Port(0); err == nil {
		t.Error("끊긴 뒤에도 창구가 열림")
	}
	s.Plug(true) // 다시 꽂으면 파일 번호가 모두 바뀐다
	old := p.files
	p, _ = reopen(t)
	changed := 0
	for path, e := range p.files {
		if old[path].id != e.id {
			changed++
		}
	}
	if changed != len(p.files) {
		t.Fatal("번호가 바뀌지 않음", changed)
	}
	if r, err = run(); err != nil || r.Already != first || r.Items+first != len(lib.Items) || len(r.Failures) > 0 {
		t.Fatalf("처음 %d, 다음 %+v %v", first, r, err)
	}
	if r.ByPhone != 0 || s.Overlap.Load() {
		t.Errorf("휴대폰이 계산한 값 %d, 겹쳐 엶 %v", r.ByPhone, s.Overlap.Load())
	}
	ledger := mover.OpenLedger(disk, p.Key())
	for _, it := range lib.Items {
		if !ledger.Moved(it) || !ledger.Safe(it) {
			t.Fatal("옮겨지지 않음", it.Key)
		}
		name := it.Name
		if !strings.Contains(name, it.Wall.Format("20060102")) {
			name = it.Wall.Format("20060102_150405_") + name
		}
		copied, err := os.ReadFile(filepath.Join(disk, it.Wall.Format("2006-01"), name))
		where := strings.Replace(strings.Replace(it.Files[0].Path, "/internal", "/내부 저장공간", 1), "/card", "/SD 카드", 1)
		source, err2 := os.ReadFile(filepath.Join(s.Root, filepath.FromSlash(where)))
		if err != nil || err2 != nil || !bytes.Equal(copied, source) {
			t.Fatal("다름", it.Key, err, err2)
		}
	}

	quiet := func(int, int, int) {}
	bad := lib.Items[3]
	target := filepath.Join(s.Root, "내부 저장공간", "DCIM")
	res, err := p.Erase(context.Background(), lib.Items[:60], func(it *library.Item) bool { return it != bad }, quiet, t.Logf)
	if err != nil || len(res.Gone) != 59 || res.Count(erase.NoCopy) != 1 || len(res.Kept) != 1 {
		t.Fatalf("%d %+v %v", len(res.Gone), res.Kept, err)
	}
	cleared := int64(0)
	for _, it := range res.Gone {
		cleared += it.Files[0].Size
	}
	if _, free, err := p.Space(); err != nil || free != 62e9+cleared {
		t.Error("지운 만큼 남은 자리가 늘지 않음", free, cleared, err)
	}
	_, after := reopen(t)
	if len(after.Items) != 61 {
		t.Error("남은 수", len(after.Items), target)
	}
	s.Refuse(true)
	if res, err = p.Erase(context.Background(), lib.Items[60:], ledger.Safe, quiet, t.Logf); len(res.Gone) != 0 {
		t.Error("거절했는데 지웠다고 함")
	}
	var e *erase.Error
	if !errors.As(err, &e) || e.Reason != erase.NotAllowed {
		t.Error(err)
	}
}

// 번호가 다른 파일을 가리키게 되었으면 지우지 않는다.
// 케이블이 빠졌는데도 Windows 가 읽기에서 돌아오지 않을 때, 붙들려 있지 않고 다시 꽂으면 이어서 옮긴다.
func TestStuck(t *testing.T) {
	s, p, lib := plug(t, 120)
	disk := filepath.Join(t.TempDir(), "갤럭시 사진")
	free := make(chan struct{})
	n := 0
	run := func() (mover.Result, error) {
		m := mover.New(p, mover.OpenLedger(disk, p.Key()), mover.Options{Root: disk, Log: t.Logf})
		m.OnItem = func(*library.Item) {
			if n++; n == 10 {
				s.Stuck.Store(&free)
				s.Plug(false)
			}
		}
		return m.Run(context.Background(), lib.Items)
	}
	at := time.Now()
	r, err := run()
	if phone.CodeOf(err) != phone.Unplugged || r.Items < 10 || r.Items == 120 || time.Since(at) > 9*time.Second {
		t.Fatal(r.Items, err, time.Since(at))
	}
	if _, _, err := p.Picture(lib.Items[0]); phone.CodeOf(err) != phone.Unplugged {
		t.Error("끊긴 뒤의 일은 바로 돌려준다", err)
	}
	p.Close()
	first := r.Items
	s.Stuck.Store(nil)
	s.Plug(true)
	p, _ = reopen(t)
	if r, err = run(); err != nil || r.Items+first != 120 || len(r.Failures) > 0 {
		t.Fatalf("처음 %d, 다음 %+v %v", first, r, err)
	}
	close(free) // 이제야 돌아온 옛 일꾼이 아무것도 망가뜨리지 않는다
	time.Sleep(200 * time.Millisecond)
	for _, it := range lib.Items {
		if !mover.OpenLedger(disk, p.Key()).Safe(it) {
			t.Fatal(it.Key)
		}
	}
}

func TestStaleNumbers(t *testing.T) {
	s, p, lib := plug(t, 40)
	_ = s.Scan() // 휴대폰이 번호를 새로 매겼는데 우리는 모른다
	before := len(lib.Items)
	res, err := p.Erase(context.Background(), lib.Items, func(*library.Item) bool { return true }, func(int, int, int) {}, func(string, ...any) {})
	if len(res.Gone) != 0 {
		t.Fatal("다른 파일을 지움", len(res.Gone), err)
	}
	if _, now := reopen(t); len(now.Items) != before {
		t.Error("사라진 것이 있음", len(now.Items))
	}
}

func TestAllow(t *testing.T) {
	root := t.TempDir()
	_ = fakegalaxy.Fill(root, 5, 1)
	g, _ := fakegalaxy.New(root)
	s := fakegalaxy.NewSession(g)
	s.Allow(false)
	wpd.Handsets = []wpd.Handset{s}
	defer func() { wpd.Handsets = nil }()
	d, _ := wpd.Devices()
	if _, err := Open(d[0]); phone.CodeOf(err) != phone.NotPaired {
		t.Error(err)
	}
	s.Allow(true)
	if p, err := Open(d[0]); err != nil {
		t.Error(err)
	} else {
		p.Close()
	}
}

func TestGrowing(t *testing.T) { // 옮기는 동안 커진 파일은 옮겼다고 하지 않는다
	s, p, lib := plug(t, 10)
	it := lib.Items[2]
	where := strings.Replace(strings.Replace(it.Files[0].Path, "/internal", "/내부 저장공간", 1), "/card", "/SD 카드", 1)
	f, err := os.OpenFile(filepath.Join(s.Root, filepath.FromSlash(where)), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("더 찍음")
	f.Close()
	disk := t.TempDir()
	r, err := mover.New(p, mover.OpenLedger(disk, p.Key()), mover.Options{Root: disk}).Run(context.Background(), lib.Items)
	if err != nil || r.Items != 9 || len(r.Failures) != 1 || r.Failures[0].Reason != "changed" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestWhen(t *testing.T) {
	defer func(l *time.Location) { time.Local = l }(time.Local)
	time.Local = time.FixedZone("KST", 9*3600)
	now := time.Date(2026, 12, 29, 20, 0, 0, 0, time.UTC)
	mod := time.Date(2026, 12, 1, 9, 9, 9, 0, time.UTC)
	for name, want := range map[string]string{
		"20261229_113000.jpg":                                   "2026-12-29 11:30:00",
		"20261229_113000(0).jpg":                                "2026-12-29 11:30:00",
		"20261229_113000_HDR.jpg":                               "2026-12-29 11:30:00",
		"IMG_20250102_030405.jpg":                               "2025-01-02 03:04:05",
		"IMG20250102030405.jpg":                                 "2025-01-02 03:04:05",
		"VID_20250102_030405.mp4":                               "2025-01-02 03:04:05",
		"PXL_20250102_030405123.jpg":                            "2025-01-02 12:04:05",
		"2013-05-01 10.20.30.jpg":                               "2013-05-01 10:20:30",
		"Screenshot_20250102-030405_KakaoTalk.png":              "2025-01-02 03:04:05",
		"Screenshot_2025-01-02-03-04-05-123_com.kakao.talk.jpg": "2025-01-02 03:04:05",
		"KakaoTalk_Photo_2025-01-02-03-04-05.jpeg":              "2025-01-02 03:04:05",
		"KakaoTalk_20250102_030405123.jpg":                      "2025-01-02 03:04:05",
		"1733450000000.jpg":                                     "2024-12-06 10:53:20",
		"IMG-20261201-WA0001.jpg":                               "2026-12-01 09:09:09",
		"IMG-20250601-WA0001.jpg":                               "2025-06-01 12:00:00",
		"DSC_0001.JPG":                                          "2026-12-01 09:09:09",
		"20269999_999999.jpg":                                   "2026-12-01 09:09:09",
		"20260230_101010.jpg":                                   "2026-12-01 09:09:09",
		"20991229_113000.jpg":                                   "2026-12-01 09:09:09",
		"P20230715.jpg":                                         "2023-07-15 12:00:00",
		"가족 01012345678.jpg":                                    "2026-12-01 09:09:09",
	} {
		if got := when(name, mod, now).Format(time.DateTime); got != want {
			t.Errorf("%s: %s, 바라는 것 %s", name, got, want)
		}
	}
	if got := when("DSC_0001.JPG", time.Time{}, now); !got.Equal(now) {
		t.Error(got)
	}
}
