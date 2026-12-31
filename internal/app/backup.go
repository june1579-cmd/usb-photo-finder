package app

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"movebox/internal/apple"
	"movebox/internal/cloud"
	"movebox/internal/drive"
)

// 아이폰 전체 백업을 시키고 지켜본다. 앱에서도, 이 PC 의 화면에서도 시작할 수 있다.

type backupJob struct {
	mu     sync.Mutex
	now    cloud.Backup
	cancel context.CancelFunc
}

func itoa(n int) string { return strconv.Itoa(n) }

// backupNow 는 지금 모습이다. 하고 있지 않을 때는 마지막으로 끝난 백업을 알려 준다.
func (a *App) backupNow() cloud.Backup {
	a.saving.mu.Lock()
	b := a.saving.now
	a.saving.mu.Unlock()
	if b.State == "" {
		b.State = "none"
	}
	if b.Last == 0 {
		a.mu.Lock()
		for _, m := range a.st.Settings.Cloud.Backups {
			if m.At > b.Last {
				b.Last, b.Size = m.At, m.Size
				if b.Phone == "" {
					b.Phone = m.Name
				}
			}
		}
		a.mu.Unlock()
	}
	return b
}

func (a *App) backupAsked(ask cloud.BackupAsk) cloud.Backup {
	j := &a.saving
	switch ask.Do {
	case "start":
		j.mu.Lock()
		if j.cancel == nil {
			ctx, cancel := context.WithCancel(context.Background())
			j.cancel, j.now = cancel, cloud.Backup{State: "waiting"}
			go a.backup(ctx, ask.Address)
		}
		j.mu.Unlock()
	case "stop":
		j.mu.Lock()
		if j.cancel != nil {
			j.cancel()
		}
		j.mu.Unlock()
	}
	return a.backupNow()
}

func (a *App) backup(ctx context.Context, address string) {
	set := func(f func(b *cloud.Backup)) {
		a.saving.mu.Lock()
		f(&a.saving.now)
		a.saving.mu.Unlock()
	}
	began := time.Now()
	problem, err := a.backupRun(ctx, address, set)
	set(func(b *cloud.Backup) {
		switch {
		case err == nil:
			b.State, b.Done = "done", 1
		case ctx.Err() != nil:
			*b = cloud.Backup{State: "none", Phone: b.Phone}
		default:
			b.State, b.Problem = "failed", problem
		}
		a.log.Printf("전체 백업: %s %s · 파일 %d개 %s · %.0f초 · %v", b.State, b.Problem, b.Files, size(b.Bytes), time.Since(began).Seconds(), err)
	})
	a.saving.mu.Lock()
	a.saving.cancel()
	a.saving.cancel = nil
	a.saving.mu.Unlock()
	a.cloudLook()
}

func (a *App) backupRun(ctx context.Context, address string, set func(func(b *cloud.Backup))) (problem string, err error) {
	a.mu.Lock()
	d, busy, st := a.serving, a.busy, a.st.Settings
	base := ""
	if d != nil {
		base = st.Cloud.Bases[d.Serial]
	}
	a.mu.Unlock()
	switch {
	case busy:
		return "busy", errBusy
	case d == nil:
		return "drive", errors.New("저장할 드라이브가 없음")
	}
	if base == "" {
		_, base = cloudPlaces(*d, st)
	}
	p, err := a.reach(address)
	if err != nil {
		switch apple.CodeOf(err) {
		case apple.NotPaired:
			return "trust", err
		case apple.Locked:
			return "locked", err
		case apple.NoService:
			return "apple", err
		}
		return "cable", err
	}
	set(func(b *cloud.Backup) { b.Phone = p.Name })
	root := pick(filepath.Join(d.Root, base), parts["backups"], st.index())
	awake := drive.KeepAwake()
	defer awake()
	how := "케이블"
	if p.Device.Address != "" {
		how = "Wi-Fi"
	}
	a.log.Printf("전체 백업 시작: %s iOS %s · %s · 암호화 %v → %s", p.Name, p.Version, how, p.Encrypts(), root)
	err = p.Backup(ctx, root, apple.BackupNews{
		Progress: func(done float64, files int, bytes int64) {
			set(func(b *cloud.Backup) {
				if b.Done, b.Files, b.Bytes = done, files, bytes; b.State != "waiting" || files > 0 {
					b.State = "running"
				}
			})
		},
		Passcode: func(waiting bool) {
			set(func(b *cloud.Backup) {
				if b.State = "running"; waiting {
					b.State = "waiting"
				}
			})
		},
	}, a.log.Printf)
	if err == nil {
		m := mark{At: time.Now().Unix(), Size: folderSize(filepath.Join(root, p.Device.UDID)), Name: p.Name}
		a.mu.Lock()
		c := &a.st.Settings.Cloud
		if c.Backups == nil {
			c.Backups = map[string]mark{}
		}
		c.Backups[p.Device.UDID] = m
		_ = a.st.Settings.save(a.home)
		a.mu.Unlock()
		set(func(b *cloud.Backup) { b.Last, b.Size = m.At, m.Size })
		return "", nil
	}
	var why *apple.BackupError
	if errors.As(err, &why) {
		switch why.Code {
		case 105:
			return "full", err
		case 207, 208:
			return "locked", err
		}
		return "phone", err
	}
	switch drive.Kind(err) {
	case "full":
		return "full", err
	case "gone":
		return "drive", err
	}
	switch apple.CodeOf(err) {
	case apple.Unplugged:
		return "lost", err
	case apple.Locked:
		return "locked", err
	}
	return "phone", err
}

// reach 는 백업할 아이폰을 부른다. 앱이 청했으면 그 아이폰을 Wi-Fi 로 부르고, 케이블로도 꽂혀 있으면 더 빠른 케이블을 쓴다.
func (a *App) reach(address string) (*apple.Phone, error) {
	wired, err := apple.Devices()
	a.mu.Lock()
	known := slices.Clone(a.st.Settings.Cloud.Phones)
	chosen := ""
	if a.st.Phone != nil && a.phone != nil {
		chosen = a.phone.Key()
	}
	a.mu.Unlock()
	if address != "" {
		for _, id := range known {
			p, e := apple.Open(apple.Device{UDID: id, Address: address})
			if e != nil {
				a.log.Printf("전체 백업: Wi-Fi 로 부르지 못함: %v", e)
				continue
			}
			if i := slices.IndexFunc(wired, func(d apple.Device) bool { return d.UDID == id }); i >= 0 {
				if q, e := apple.Open(wired[i]); e == nil {
					return q, nil
				}
			}
			return p, nil
		}
	}
	if err != nil {
		return nil, err
	}
	if len(wired) == 0 {
		return nil, errors.New("케이블로 꽂힌 아이폰이 없음")
	}
	if i := slices.IndexFunc(wired, func(d apple.Device) bool { return d.UDID == chosen }); i > 0 {
		return apple.Open(wired[i])
	}
	return apple.Open(wired[0])
}

// met 은 케이블로 꽂힌 아이폰을 기억하고, 서버를 켜 두었으면 다음부터 Wi-Fi 로도 백업할 수 있게 해 둔다.
func (a *App) met(h handset) {
	p, ok := h.(*iphone)
	if !ok {
		return
	}
	a.mu.Lock()
	c := &a.st.Settings.Cloud
	if !slices.Contains(c.Phones, p.Key()) {
		c.Phones = append(c.Phones, p.Key())
		_ = a.st.Settings.save(a.home)
	}
	on := c.On
	a.mu.Unlock()
	go func() {
		if _, err := a.signLook(p.Phone); err != nil {
			a.log.Printf("아이폰 앱을 살피지 못함: %v", err)
		}
	}()
	if on {
		go func() {
			if err := p.AllowAir(); err != nil {
				a.log.Printf("Wi-Fi 백업을 켜지 못함: %v", err)
			}
		}()
	}
}

func folderSize(dir string) (n int64) {
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if st, err := d.Info(); err == nil {
				n += st.Size()
			}
		}
		return nil
	})
	return n
}

// offerRestore 는 가장 최근 백업을 'Apple 기기' 앱(또는 iTunes)의 백업 목록에 보이게 하고 그 앱을 연다. 복원은 Apple 의 앱이 한다.
// 용량이 커서 복사하지 않고, 백업 폴더로 이어지는 길만 만든다.
func (a *App) offerRestore() error {
	a.mu.Lock()
	d, st := a.serving, a.st.Settings
	base := ""
	if d != nil {
		base = st.Cloud.Bases[d.Serial]
	}
	var id string
	var last int64
	for k, m := range st.Cloud.Backups {
		if m.At > last {
			id, last = k, m.At
		}
	}
	a.mu.Unlock()
	if d == nil || id == "" {
		return errors.New("복원할 백업이 없음")
	}
	from := filepath.Join(pick(filepath.Join(d.Root, base), parts["backups"], st.index()), id)
	if _, err := os.Stat(filepath.Join(from, "Manifest.plist")); err != nil {
		return err
	}
	n := 0
	for _, dir := range appleBackups() {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			continue
		}
		to := filepath.Join(dir, id)
		if st, err := os.Lstat(to); err == nil {
			if st.Mode()&fs.ModeSymlink != 0 || st.Mode()&fs.ModeIrregular != 0 { // 전에 만든 길
				if err = os.Remove(to); err != nil {
					return err
				}
			} else if err = os.Rename(to, to+"-"+st.ModTime().Format("20060102-150405")); err != nil { // Apple 의 앱이 만든 백업은 지우지 않고, 그 앱이 보관본으로 아는 이름으로 바꾼다
				return err
			}
		}
		if err := junction(to, from); err != nil {
			a.log.Printf("복원할 길을 만들지 못함 %s: %v", to, err)
			continue
		}
		n++
	}
	if n == 0 {
		return errors.New("백업을 보이게 하지 못함")
	}
	a.log.Printf("복원할 수 있게 함: %s", from)
	startApple(a.log)
	return nil
}
