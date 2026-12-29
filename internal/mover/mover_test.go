package mover_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"movebox/internal/apple"
	"movebox/internal/fakephone"
	"movebox/internal/library"
	"movebox/internal/mover"
)

const kst = 9 * 3600

type bench struct {
	t     *testing.T
	media string
	disk  string
	fake  *fakephone.Phone
	phone *apple.Phone
	lib   *library.Library
	logs  []string
	mu    sync.Mutex
	items int
}

func shots(n int) []fakephone.Shot {
	begin := time.Date(2025, 6, 28, 0, 0, 0, 0, time.UTC)
	var out []fakephone.Shot
	for i := 0; i < n; i++ {
		s := fakephone.Shot{Dir: fmt.Sprintf("%dAPPLE", 100+i/50), Name: fmt.Sprintf("IMG_%04d.HEIC", i+1), Size: 20000 + i*137, Taken: begin.Add(time.Duration(i) * 5 * time.Hour), Zone: kst}
		switch i % 10 {
		case 3:
			s.Name, s.Video, s.Seconds, s.Size = fmt.Sprintf("IMG_%04d.MOV", i+1), true, 9, 3<<20+i*1001
		case 5:
			s.Live = 1<<20 + i
		case 7:
			s.Edited = 30000 + i
		}
		out = append(out, s)
	}
	return out
}

func setup(t *testing.T, list []fakephone.Shot) *bench {
	t.Helper()
	b := &bench{t: t, media: t.TempDir(), disk: filepath.Join(t.TempDir(), "아이폰 사진")}
	if d := os.Getenv("MOVEBOX_TEST_DISK"); d != "" { // exFAT, FAT32 로 꾸민 드라이브에서 시험할 때
		dir, err := os.MkdirTemp(d, "시험")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		b.disk = filepath.Join(dir, "아이폰 사진")
	}
	if err := fakephone.Build(b.media, list, true); err != nil {
		t.Fatal(err)
	}
	var err error
	if b.fake, err = fakephone.Start(b.media, "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.fake.Close)
	t.Setenv("USBMUXD_SOCKET_ADDRESS", b.fake.Address())
	b.open()
	if b.lib, err = library.Read(func() (*apple.AFC, error) { return b.phone.Files(5 * time.Second) }, t.TempDir(), nil, nil); err != nil || !b.lib.ByList {
		t.Fatal(err, b.lib.ListErr)
	}
	return b
}

func (b *bench) open() {
	b.t.Helper()
	d, err := apple.Devices()
	if err != nil || len(d) == 0 {
		b.t.Fatal(d, err)
	}
	if b.phone, err = apple.Open(d[0]); err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) run(ctx context.Context, tweak func(*mover.Mover, *mover.Options)) (mover.Result, error) {
	opt := mover.Options{Root: b.disk, Log: func(f string, a ...any) { b.mu.Lock(); b.logs = append(b.logs, fmt.Sprintf(f, a...)); b.mu.Unlock() }}
	probe := mover.New(b.phone, nil, opt)
	if tweak != nil {
		tweak(probe, &opt)
	}
	m := mover.New(b.phone, mover.OpenLedger(b.disk, b.phone.Device.UDID), opt)
	b.items = 0
	m.OnItem = func(*library.Item) { b.items++ }
	m.OnProgress = probe.OnProgress
	return m.Run(ctx, b.lib.Items)
}

// check 는 외장하드의 모든 파일이 아이폰의 원본과 한 바이트도 다르지 않은지 본다.
func (b *bench) check() {
	b.t.Helper()
	l := mover.OpenLedger(b.disk, b.phone.Device.UDID)
	want := map[string]bool{}
	for _, it := range b.lib.Items {
		if !l.Moved(it) || !l.Safe(it) {
			b.t.Errorf("옮겨지지 않음: %s", it.Key)
			continue
		}
		stem := it.Wall.Format("2006-01/20060102_150405_") + strings.TrimSuffix(it.Name, filepath.Ext(it.Name))
		for _, f := range it.Files {
			name := stem + filepath.Ext(f.Path)
			if f.Role == library.Edited || f.Role == library.EditedVideo {
				name = stem + "_편집본" + strings.ToUpper(filepath.Ext(f.Path))
			}
			want[name] = true
			a, err := os.ReadFile(filepath.Join(b.media, f.Path))
			c, err2 := os.ReadFile(filepath.Join(b.disk, name))
			if err != nil || err2 != nil || !bytes.Equal(a, c) {
				b.t.Errorf("다름: %s (%v %v) %d %d", name, err, err2, len(a), len(c))
			}
			slack := time.Millisecond
			if os.Getenv("MOVEBOX_TEST_DISK") != "" {
				slack = 2 * time.Second
			}
			if st, err := os.Stat(filepath.Join(b.disk, name)); err == nil && st.ModTime().Sub(it.Taken).Abs() > slack {
				b.t.Errorf("날짜: %s %v %v", name, st.ModTime(), it.Taken)
			}
		}
	}
	for _, f := range b.files() {
		if !want[f] {
			b.t.Errorf("남은 파일: %s", f)
		}
	}
}

func (b *bench) files() []string {
	var out []string
	filepath.Walk(b.disk, func(p string, st os.FileInfo, err error) error {
		if err == nil && !st.IsDir() && !strings.Contains(p, ".movebox") {
			rel, _ := filepath.Rel(b.disk, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func TestMoveAll(t *testing.T) {
	for name, set := range map[string]func(*fakephone.Phone){
		"보통":           func(p *fakephone.Phone) {},
		"답이 뒤섞임":       func(p *fakephone.Phone) { p.Shuffle = true },
		"옛 iOS":        func(p *fakephone.Phone) { p.NoReadAt, p.NoHash = true, true },
		"한 바이트 틀리게 옴":  func(p *fakephone.Phone) { p.Corrupt = "IMG_0014" },
		"큰 동영상이 틀리게 옴": func(p *fakephone.Phone) { p.Corrupt, p.NoHash = "IMG_0054", false },
	} {
		t.Run(name, func(t *testing.T) {
			b := setup(t, shots(120))
			b.fake.Set(set)
			var last mover.Progress
			r, err := b.run(context.Background(), func(m *mover.Mover, _ *mover.Options) { m.OnProgress = func(p mover.Progress) { last = p } })
			if err != nil || r.Items != 120 || len(r.Failures) > 0 || r.Already != 0 || b.items != 120 {
				t.Fatalf("%+v %v %v", r, err, b.logs)
			}
			if last.Bytes != last.Total || last.Files != last.All || last.Files != 144 {
				t.Errorf("%+v", last)
			}
			if name == "옛 iOS" && (r.ByPhone != 0 || r.ByStream != 144) || name != "옛 iOS" && r.ByPhone != 144 {
				t.Errorf("%+v", r)
			}
			if strings.Contains(name, "틀리게") && !strings.Contains(strings.Join(b.logs, "\n"), "다시 받음") {
				t.Error("틀린 것을 알아채지 못함", b.logs)
			}
			b.check()
			sent := b.fake.Sent
			r, err = b.run(context.Background(), nil) // 다시 하면 할 일이 없다
			if err != nil || r.Items != 0 || r.Already != 120 || b.fake.Sent-sent > 100000 {
				t.Fatalf("%+v %v %d", r, err, b.fake.Sent-sent)
			}
		})
	}
}

func TestPipelined(t *testing.T) {
	b := setup(t, shots(60))
	b.fake.Set(func(p *fakephone.Phone) { p.Latency = 5 * time.Millisecond }) // 케이블을 오가는 시간
	if _, err := b.run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	b.check()
}

func TestUnplugAndContinue(t *testing.T) {
	b := setup(t, shots(100))
	b.fake.Set(func(p *fakephone.Phone) { p.CutAfter = 17 << 20 })
	r, err := b.run(context.Background(), nil)
	if apple.CodeOf(err) != apple.Unplugged || r.Items == 0 || r.Items == 100 {
		t.Fatalf("%+v %v", r, err)
	}
	for _, f := range b.files() {
		if strings.HasSuffix(f, ".moving") {
			t.Error("받다 만 파일이 남음", f)
		}
	}
	first := r.Items
	b.fake.Set(func(p *fakephone.Phone) { p.Plugged = true })
	b.open()
	r, err = b.run(context.Background(), nil)
	if err != nil || r.Items+first != 100 || r.Already != first {
		t.Fatalf("%+v %v 처음 %d", r, err, first)
	}
	b.check()
}

func TestStop(t *testing.T) {
	b := setup(t, shots(100))
	b.fake.Set(func(p *fakephone.Phone) { p.Rate = 20 << 20 })
	ctx, cancel := context.WithCancel(context.Background())
	r, err := b.run(ctx, func(m *mover.Mover, _ *mover.Options) {
		m.OnProgress = func(p mover.Progress) {
			if p.Bytes > 6<<20 { // 얼마쯤 받은 뒤에 멈춘다
				cancel()
			}
		}
	})
	if !mover.Stopped(err) || r.Items == 0 || r.Items == 100 || r.Seconds > 10 {
		t.Fatalf("%+v %v", r, err)
	}
	b.fake.Set(func(p *fakephone.Phone) { p.Rate = 0 })
	if _, err = b.run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	b.check()
}

func TestFoundWithoutLedger(t *testing.T) {
	b := setup(t, shots(40))
	if _, err := b.run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	before := b.files()
	os.RemoveAll(filepath.Join(b.disk, ".movebox")) // 기록을 잃어버림
	sent := b.fake.Sent
	r, err := b.run(context.Background(), nil)
	if err != nil || r.Already != 40 || b.fake.Sent-sent > 100000 {
		t.Fatalf("%+v %v %d", r, err, b.fake.Sent-sent)
	}
	if after := b.files(); strings.Join(after, "|") != strings.Join(before, "|") {
		t.Fatal(after)
	}
	b.check()

	// 이름과 크기는 같은데 내용이 다른 파일은 덮어쓰지 않고 (2)를 붙인다
	os.RemoveAll(filepath.Join(b.disk, ".movebox"))
	victim := filepath.Join(b.disk, filepath.FromSlash(before[0]))
	st, _ := os.Stat(victim)
	os.WriteFile(victim, make([]byte, st.Size()), 0o644)
	r, err = b.run(context.Background(), nil)
	if err != nil || r.Items != 1 || r.Already != 39 {
		t.Fatalf("%+v %v", r, err)
	}
	ext := filepath.Ext(before[0])
	if after := b.files(); len(after) != len(before)+1 || !contains(after, strings.TrimSuffix(before[0], ext)+" (2)"+ext) {
		t.Fatal(after)
	}
}

func TestDeletedCopyIsMovedAgain(t *testing.T) {
	b := setup(t, shots(20))
	if _, err := b.run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(b.disk, filepath.FromSlash(b.files()[5])))
	l := mover.OpenLedger(b.disk, b.phone.Device.UDID)
	missing := 0
	for _, it := range b.lib.Items {
		if !l.Moved(it) {
			missing++
			if l.Safe(it) {
				t.Error("지워도 된다고 잘못 말함")
			}
		}
	}
	if missing != 1 {
		t.Fatal(missing)
	}
	if r, err := b.run(context.Background(), nil); err != nil || r.Items != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	b.check()
}

func TestSmallTroubles(t *testing.T) {
	b := setup(t, shots(30))
	os.Remove(filepath.Join(b.media, b.lib.Items[4].Files[0].Path)) // 목록을 읽은 뒤에 폰에서 지움
	r, err := b.run(context.Background(), func(_ *mover.Mover, o *mover.Options) { o.FAT = func(n int64) bool { return n > 3<<20 } })
	reasons := map[string]int{}
	for _, f := range r.Failures {
		reasons[f.Reason]++
	}
	if err != nil || r.Items != 26 || reasons["missing"] != 1 || reasons["toobig"] != 3 {
		t.Fatalf("%+v %v %v", r, err, reasons)
	}
}

func TestDiskFull(t *testing.T) {
	if _, err := os.Stat("/dev/full"); err != nil {
		t.Skip("리눅스에서만")
	}
	b := setup(t, shots(5))
	b.disk = "/proc/없는곳"
	_, err := b.run(context.Background(), nil)
	var d *mover.ErrDisk
	if !errors.As(err, &d) {
		t.Fatal(err)
	}
}

func contains(all []string, one string) bool {
	for _, s := range all {
		if s == one {
			return true
		}
	}
	return false
}
