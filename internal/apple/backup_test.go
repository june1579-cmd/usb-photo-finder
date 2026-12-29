package apple

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"howett.net/plist"

	"movebox/internal/fakephone"
)

func sameFiles(t *testing.T, root string, want map[string]string) {
	t.Helper()
	if len(want) == 0 {
		t.Fatal("아이폰이 끝까지 가지 못함")
	}
	for name, sum := range want {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		if got := sha1.Sum(b); hex.EncodeToString(got[:]) != sum {
			t.Fatalf("%s 의 내용이 다름", name)
		}
	}
}

// 처음 백업, 바뀐 것만 다시 백업, 도중에 끊겼다가 다시, Wi-Fi 로 백업까지 아이폰이 보낸 것과 똑같이 남는지 본다.
func TestBackup(t *testing.T) {
	media, root := t.TempDir(), t.TempDir()
	p, err := fakephone.Start(media, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	t.Setenv("USBMUXD_SOCKET_ADDRESS", p.Address())
	plan := func(f func(b *fakephone.BackupPlan)) { p.Set(func(p *fakephone.Phone) { f(&p.Backup) }) }
	result := func() (b fakephone.BackupPlan) { p.Set(func(p *fakephone.Phone) { b = p.Backup }); return }
	plan(func(b *fakephone.BackupPlan) { b.Files, b.Ask = 60, 300*time.Millisecond })
	open := func(address string) *Phone {
		d, err := Devices()
		if err != nil || len(d) != 1 {
			t.Fatal(d, err)
		}
		d[0].Address = address
		phone, err := Open(d[0])
		if err != nil {
			t.Fatal(err)
		}
		return phone
	}
	phone := open("")
	var asked, closed atomic.Bool
	var last atomic.Int64
	news := BackupNews{Progress: func(done float64, files int, bytes int64) { last.Store(int64(done * 100)) }, Passcode: func(w bool) {
		if w {
			asked.Store(true)
		} else {
			closed.Store(true)
		}
	}}
	if err = phone.Backup(t.Context(), root, news, t.Logf); err != nil {
		t.Fatal(err)
	}
	sameFiles(t, root, result().Want)
	if !asked.Load() || !closed.Load() || last.Load() != 100 {
		t.Error("암호를 묻는 화면이나 진행을 알리지 않음", asked.Load(), closed.Load(), last.Load())
	}
	time.Sleep(100 * time.Millisecond)
	if s := result().Seen; !slices.Contains(s, "syncDidStart") || !slices.Contains(s, "syncDidFinish") {
		t.Error("동기화 자리를 맡고 놓지 않음", s)
	}
	raw, _ := os.ReadFile(filepath.Join(root, fakephone.UDID, "Info.plist"))
	var info struct {
		Name string         `plist:"Device Name"`
		Apps map[string]any `plist:"Applications"`
		All  []string       `plist:"Installed Applications"`
		When time.Time      `plist:"Last Backup Date"`
	}
	if _, err = plist.Unmarshal(raw, &info); err != nil || info.Name != "바다의 iPhone" || info.Apps["com.kakao.talk"] == nil || len(info.All) != 2 || info.When.IsZero() {
		t.Error("겉표지", info, err)
	}
	plan(func(b *fakephone.BackupPlan) { b.Ask, b.Changed, b.CutAt = 0, 9, 4 })
	if err = phone.Backup(t.Context(), root, BackupNews{}, t.Logf); CodeOf(err) != Unplugged {
		t.Fatal("끊겼는데", err)
	}
	if err = phone.Backup(t.Context(), root, BackupNews{}, t.Logf); err != nil {
		t.Fatal(err)
	}
	sameFiles(t, root, result().Want)
	if _, err = os.Stat(filepath.Join(root, fakephone.UDID, "Snapshot")); err == nil {
		t.Error("받던 자리가 남음")
	}

	port, err := p.Air()
	if err != nil {
		t.Fatal(err)
	}
	LockdownPort = port
	if d, _ := Devices(); true {
		d[0].Address = "127.0.0.1"
		if _, err = Open(d[0]); err == nil {
			t.Error("Wi-Fi 를 켜기 전인데 연결됨")
		}
	}
	LockdownPort = 62078
	if err = phone.AllowAir(); err != nil {
		t.Fatal(err)
	}
	LockdownPort = port
	defer func() { LockdownPort = 62078 }()
	plan(func(b *fakephone.BackupPlan) { b.Changed, b.Want = 3, nil })
	if err = open("127.0.0.1").Backup(t.Context(), root, BackupNews{}, t.Logf); err != nil {
		t.Fatal("Wi-Fi", err)
	}
	sameFiles(t, root, result().Want)
}

func TestBackupRefused(t *testing.T) {
	p, err := fakephone.Start(t.TempDir(), "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	t.Setenv("USBMUXD_SOCKET_ADDRESS", p.Address())
	d, _ := Devices()
	phone, err := Open(d[0])
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "백업")
	p.Set(func(p *fakephone.Phone) { p.Backup.Refuse = 208 })
	var why *BackupError
	if err = phone.Backup(t.Context(), root, BackupNews{}, t.Logf); !errors.As(err, &why) || why.Code != 208 {
		t.Error("암호를 넣지 않음:", err)
	}
	p.Set(func(p *fakephone.Phone) { p.Backup.Refuse, p.Backup.Escape = 0, true })
	if err = phone.Backup(t.Context(), root, BackupNews{}, t.Logf); err == nil || !strings.Contains(err.Error(), "밖") {
		t.Error("폴더 밖에 적으려는 것을 받음:", err)
	}
	if _, err = os.Stat(filepath.Join(filepath.Dir(filepath.Dir(root)), "밖.txt")); err == nil {
		t.Error("폴더 밖에 적음")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer cancel()
	p.Set(func(p *fakephone.Phone) { p.Backup.Escape, p.Backup.Ask = false, 5*time.Second })
	began := time.Now()
	if err = phone.Backup(ctx, root, BackupNews{}, t.Logf); !errors.Is(err, context.DeadlineExceeded) || time.Since(began) > 2*time.Second {
		t.Error("멈추기:", err, time.Since(began))
	}
}
