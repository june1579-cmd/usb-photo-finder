// Package app 은 화면과 일꾼들 사이에서 순서를 정한다. 화면은 /api/state 를 되풀이해 읽어 그린다.
package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"movebox/internal/apple"
	"movebox/internal/drive"
	"movebox/internal/erase"
	"movebox/internal/library"
	"movebox/internal/mover"
)

// Version 은 빌드할 때 채운다.
var Version = "개발판"

// Phase 는 지금 화면에 보일 단계다.
type Phase string

const (
	PhaseApple   Phase = "apple"   // 이 PC 에 Apple 창구가 없음
	PhasePhone   Phase = "phone"   // 아이폰을 기다림
	PhaseTrust   Phase = "trust"   // '신뢰'를 기다림
	PhaseLocked  Phase = "locked"  // 잠금 해제를 기다림
	PhaseReading Phase = "reading" // 목록을 읽는 중
	PhaseReady   Phase = "ready"
	PhaseMoving  Phase = "moving"
	PhaseErasing Phase = "erasing"
)

type phoneInfo struct {
	Name    string `json:"name"`
	Model   string `json:"model"`
	Version string `json:"version"`
	Total   int64  `json:"total"`
	Free    int64  `json:"free"`
}

type readingInfo struct {
	Stage string `json:"stage"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
}

type libraryInfo struct {
	V         int   `json:"v"`
	Count     int   `json:"count"`
	Bytes     int64 `json:"bytes"`
	Hidden    int   `json:"hidden"`
	Trashed   int   `json:"trashed"`
	CloudOnly int   `json:"cloudOnly"`
	ByList    bool  `json:"byList"`
}

type moveInfo struct {
	Items    int     `json:"items"` // 고른 사진 수
	Done     int     `json:"done"`  // 옮긴 사진 수
	Bytes    int64   `json:"bytes"`
	Total    int64   `json:"total"`
	Speed    float64 `json:"speed"`
	Average  float64 `json:"average"`
	Left     float64 `json:"left"` // 초
	Name     string  `json:"name"`
	Last     int     `json:"last"`     // 방금 옮긴 사진의 번호
	Wait     string  `json:"wait"`     // phone, trust, locked, drive: 다시 연결되기를 기다림
	Stopping bool    `json:"stopping"` // 멈추는 중
	Checking bool    `json:"checking"` // 다 받고 마지막 검사 중
}

type failInfo struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type resultInfo struct {
	Kind      string     `json:"kind"` // move, erase
	Items     int        `json:"items"`
	Bytes     int64      `json:"bytes"`
	Seconds   float64    `json:"seconds"`
	Speed     float64    `json:"speed"`
	Already   int        `json:"already"`
	Stopped   bool       `json:"stopped"`
	Problem   string     `json:"problem"` // full, denied, gone, disk …
	Failures  []failInfo `json:"failures"`
	Failed    int        `json:"failed"`
	Unmatched int        `json:"unmatched"`
	Uncopied  int        `json:"uncopied"`
	Unseen    int        `json:"unseen"` // 편집한 결과를 볼 수 없어 원본만 옮긴 것
	Refused   int        `json:"refused"`
	Edited    int        `json:"edited"`  // 남은 것 가운데 편집한 사진
	ByPhone   bool       `json:"byPhone"` // 아이폰이 계산한 값으로 검사함
}

type eraseInfo struct {
	Found int `json:"found"`
	Done  int `json:"done"`
	Total int `json:"total"`
}

type state struct {
	Phase    Phase         `json:"phase"`
	Version  string        `json:"version"`
	Phone    *phoneInfo    `json:"phone"`
	Drives   []drive.Drive `json:"drives"`
	Drive    *drive.Drive  `json:"drive"`
	Reading  *readingInfo  `json:"reading"`
	Library  *libraryInfo  `json:"library"`
	MovedV   int           `json:"movedV"`
	Move     *moveInfo     `json:"move"`
	Erase    *eraseInfo    `json:"erase"`
	Result   *resultInfo   `json:"result"`
	Settings Settings      `json:"settings"`
	Starting bool          `json:"starting"` // Apple 기기 앱을 여는 중
	Counted  bool          `json:"counted"`  // 이미 옮긴 것을 다 셈
}

// Desk 는 Windows 창이 해 주는 일이다.
type Desk interface {
	PickFolder(title, start string) string
	Title(text string)
	Attention() // 끝났음을 알린다
}

// App 은 프로그램 하나다.
type App struct {
	log  *Log
	home string
	temp string
	desk Desk

	mu     sync.Mutex
	st     state
	phone  *apple.Phone
	lib    *library.Library
	moved  []bool // 옮긴 것인지. 아직 세지 않았으면 nil
	thumbs *apple.AFC
	cancel context.CancelFunc // 지금 하는 일을 멈춘다
	busy   bool
	reread bool // 목록을 다시 읽으라고 함
	quit   chan struct{}

	counting  sync.Mutex
	counted   int
	thumbLock sync.Mutex
	thumbTry  time.Time
	noThumb   sync.Once
	making    chan struct{}
	spaceAt   time.Time    // 아이폰의 남은 자리를 마지막으로 물은 때
	fromPhone atomic.Int32 // 작은 사진을 어디서 얻었는지 센다(기록에만 쓴다)
	fromFile  atomic.Int32
	without   atomic.Int32
}

// New 는 프로그램을 준비한다. dir 은 프로그램 폴더다.
func New(dir string) *App {
	h := home(dir)
	a := &App{log: openLog(h), home: h, temp: os.TempDir(), quit: make(chan struct{}), making: make(chan struct{}, 2)}
	a.st = state{Phase: PhasePhone, Version: Version, Settings: loadSettings(h)}
	a.log.Printf("시작: 무브박스 %s · %s · %s", Version, systemName(), h)
	return a
}

// Start 는 아이폰과 드라이브를 살피기 시작한다.
func (a *App) Start(desk Desk) {
	a.desk = desk
	go a.watchPhone()
	go a.watchDrives()
}

// Close 는 하던 일을 멈추고 끝낸다.
func (a *App) Close() {
	a.mu.Lock()
	if a.cancel != nil {
		a.cancel()
	}
	a.mu.Unlock()
	close(a.quit)
	for i := 0; i < 80 && a.Busy(); i++ { // 다 받은 파일의 검사를 마칠 틈을 준다
		time.Sleep(100 * time.Millisecond)
	}
	a.log.Printf("끝 · 작은 사진: 사진 앱에서 %d · 원본에서 만듦 %d · 없음 %d", a.fromPhone.Load(), a.fromFile.Load(), a.without.Load())
}

// Busy 는 옮기거나 지우는 중인지 본다.
func (a *App) Busy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.busy
}

func (a *App) set(f func(*state)) {
	a.mu.Lock()
	f(&a.st)
	a.mu.Unlock()
}

func (a *App) sleep(d time.Duration) bool {
	select {
	case <-a.quit:
		return false
	case <-time.After(d):
		return true
	}
}

// ---------------------------------------------------------------- 드라이브

func (a *App) watchDrives() {
	last := drive.Letters()
	a.lookDrives()
	for a.sleep(1200 * time.Millisecond) {
		if now := drive.Letters(); now != last {
			last = now
			a.lookDrives()
		}
	}
}

func (a *App) lookDrives() {
	all := drive.List()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.st.Drives = all
	before := ""
	if a.st.Drive != nil {
		before = a.st.Drive.Serial
	}
	want := a.st.Settings.Serial
	if before != "" {
		want = before
	}
	a.st.Drive = drive.Best(all, want)
	after := ""
	if a.st.Drive != nil {
		after = a.st.Drive.Serial
	}
	if before != after {
		a.log.Printf("외장하드: %s", describe(a.st.Drive))
	}
	if !a.busy {
		go a.recount()
	}
}

func describe(d *drive.Drive) string {
	if d == nil {
		return "없음"
	}
	return d.Root + " " + d.Label + " " + d.FS + " " + size(d.Total) + " 중 " + size(d.Free) + " 남음"
}

// root 는 사진을 넣을 폴더다. a.mu 를 쥔 채 부른다.
func (a *App) root() string {
	if a.st.Drive == nil {
		return ""
	}
	return filepath.Join(a.st.Drive.Root, a.st.Settings.Folder)
}

// recount 는 외장하드의 옮긴 기록을 읽고, 어떤 사진이 이미 옮겨졌는지 다시 센다.
// 잠든 하드디스크를 깨우느라 몇 초 걸릴 수 있어 화면을 붙잡지 않게 자물쇠 밖에서 읽는다.
func (a *App) recount() {
	a.counting.Lock()
	defer a.counting.Unlock()
	a.mu.Lock()
	lib, phone, root := a.lib, a.phone, a.root()
	if lib == nil || a.busy {
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	moved := make([]bool, len(lib.Items))
	n := 0
	if root != "" && phone != nil {
		ledger := mover.OpenLedger(root, phone.Device.UDID)
		for i, it := range lib.Items {
			if moved[i] = ledger.Moved(it); moved[i] {
				n++
			}
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lib != lib || a.root() != root || a.busy { // 그사이 바뀌었으면 다시 부른 쪽이 센다
		return
	}
	if a.moved == nil || n != a.counted {
		a.log.Printf("이미 옮긴 것: %d / %d", n, len(moved))
	}
	a.moved, a.counted = moved, n
	a.st.MovedV++
	a.st.Counted = true
}

// ---------------------------------------------------------------- 아이폰

func (a *App) watchPhone() {
	started := false // Apple 기기 앱을 한 번 열어 보았는지
	var trouble string
	for ; ; a.sleep(1000 * time.Millisecond) {
		select {
		case <-a.quit:
			return
		default:
		}
		if a.Busy() {
			continue
		}
		found, err := apple.Devices()
		if apple.CodeOf(err) == apple.NoService {
			a.forget()
			if !started {
				started = true
				a.set(func(s *state) { s.Phase, s.Starting = PhaseApple, true })
				ok := startApple(a.log)
				if ok {
					for i := 0; i < 24 && !apple.ServiceRunning(); i++ {
						a.sleep(500 * time.Millisecond)
					}
				}
				a.set(func(s *state) { s.Starting = false })
				continue
			}
			a.set(func(s *state) { s.Phase = PhaseApple })
			continue
		}
		if err != nil || len(found) == 0 {
			a.forget()
			a.set(func(s *state) { s.Phase = PhasePhone })
			continue
		}
		a.mu.Lock()
		same := a.phone != nil && a.phone.Device == found[0] && a.lib != nil && !a.reread
		a.mu.Unlock()
		if same {
			if time.Since(a.spaceAt) > 20*time.Second { // iOS 는 지운 자리를 조금 뒤에 비우기도 한다
				a.lookSpace(false)
			}
			continue
		}
		a.forget()
		p, err := apple.Open(found[0])
		if err != nil {
			if t := err.Error(); t != trouble {
				trouble = t
				a.log.Printf("아이폰 열기: %v", err)
			}
			a.set(func(s *state) {
				switch apple.CodeOf(err) {
				case apple.NotPaired:
					s.Phase = PhaseTrust
				case apple.Locked:
					s.Phase = PhaseLocked
				default:
					s.Phase = PhasePhone
				}
			})
			continue
		}
		trouble = ""
		if err = a.read(p); err != nil {
			a.log.Printf("목록 읽기 실패: %v", err)
			a.forget()
			a.set(func(s *state) {
				s.Phase = PhasePhone
				if apple.CodeOf(err) == apple.Locked {
					s.Phase = PhaseLocked
				}
			})
		}
	}
}

func (a *App) forget() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.thumbs != nil {
		a.thumbs.Close()
		a.thumbs = nil
	}
	if a.phone == nil && a.lib == nil {
		return
	}
	a.phone, a.lib, a.moved, a.reread = nil, nil, nil, false
	a.st.Phone, a.st.Library, a.st.Reading, a.st.Counted = nil, nil, nil, false
}

// space 는 아이폰의 저장 공간이다. 아이폰의 설정 화면과 같은 값을 먼저 묻고, 답하지 않으면 파일 창구의 값을 쓴다.
func space(p *apple.Phone, files *apple.AFC) (total, free int64, how string) {
	raw, rawFree, _ := files.Space()
	total, free, all, err := p.Usage()
	how = fmt.Sprintf("비어 있는 자리 %s", size(rawFree))
	for _, k := range slices.Sorted(maps.Keys(all)) {
		if all[k] > 1<<20 {
			how += fmt.Sprintf(" · %s %s", k, size(all[k]))
		}
	}
	if err != nil {
		return raw, rawFree, how + " · " + err.Error()
	}
	return total, max(free, rawFree), how
}

// lookSpace 는 아이폰의 남은 자리를 다시 물어 화면에 고쳐 적는다.
func (a *App) lookSpace(tell bool) {
	a.spaceAt = time.Now()
	a.mu.Lock()
	p := a.phone
	a.mu.Unlock()
	if p == nil {
		return
	}
	files, err := p.Files(10 * time.Second)
	if err != nil {
		return
	}
	defer files.Close()
	total, free, how := space(p, files)
	if total == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.phone != p || a.st.Phone == nil {
		return
	}
	if tell || (a.st.Phone.Free-free > 1e9 || free-a.st.Phone.Free > 1e9) {
		a.log.Printf("아이폰의 남은 자리: %s 중 %s (%s)", size(total), size(free), how)
	}
	info := *a.st.Phone
	info.Total, info.Free = total, free
	a.st.Phone = &info
}

func (a *App) read(p *apple.Phone) error {
	began := time.Now()
	files, err := p.Files(60 * time.Second)
	if err != nil {
		return err
	}
	defer files.Close()
	total, free, how := space(p, files)
	if total == 0 {
		return errors.New("저장 공간을 알 수 없음")
	}
	a.spaceAt = time.Now()
	a.log.Printf("아이폰: %s · %s · iOS %s · %s 중 %s 남음 (%s)", p.Name, p.Model, p.Version, size(total), size(free), how)
	a.set(func(s *state) {
		s.Phase = PhaseReading
		s.Phone = &phoneInfo{Name: p.Name, Model: modelName(p.Model), Version: p.Version, Total: total, Free: free}
		s.Reading = &readingInfo{}
	})
	lib, err := library.Read(files, a.temp, func(stage string, done, total int64) {
		a.set(func(s *state) { s.Reading = &readingInfo{Stage: stage, Done: done, Total: total} })
	})
	if err != nil {
		return err
	}
	photos, videos, edited, live, unseen := 0, 0, 0, 0, 0
	info := libraryInfo{Count: len(lib.Items), Trashed: lib.Trashed, CloudOnly: lib.CloudOnly, ByList: lib.ByList}
	for _, it := range lib.Items {
		info.Bytes += it.Size
		if it.Hidden {
			info.Hidden++
		}
		if it.Video {
			videos++
		} else {
			photos++
		}
		if it.Edited {
			edited++
		}
		if it.Live {
			live++
		}
		if it.Unseen {
			unseen++
		}
	}
	a.log.Printf("목록: 사진 %d · 동영상 %d · %s · 라이브 %d · 편집 %d(볼 수 없는 것 %d) · 숨김 %d · 지운 항목 %d · iCloud 에만 %d · 사진 앱 목록 %v (%v) · %.1f초",
		photos, videos, size(info.Bytes), live, edited, unseen, info.Hidden, info.Trashed, info.CloudOnly, lib.ByList, lib.ListErr, time.Since(began).Seconds())
	thumbs, err := p.Files(20 * time.Second)
	if err != nil {
		thumbs = nil
	}
	a.mu.Lock()
	a.phone, a.lib, a.moved, a.thumbs, a.reread = p, lib, nil, thumbs, false
	info.V = int(time.Now().UnixMilli() % 1e9)
	a.st.Library, a.st.Reading, a.st.Phase, a.st.Counted = &info, nil, PhaseReady, false
	a.mu.Unlock()
	a.recount()
	return nil
}

// ---------------------------------------------------------------- 옮기기

var errBusy = errors.New("다른 일을 하는 중")

func (a *App) pick(ids []int) []*library.Item {
	var out []*library.Item
	for _, i := range ids {
		if i >= 0 && i < len(a.lib.Items) {
			out = append(out, a.lib.Items[i])
		}
	}
	return out
}

func (a *App) begin(phase Phase) (context.Context, error) {
	if a.busy || a.lib == nil || a.phone == nil || a.st.Drive == nil || a.moved == nil {
		return nil, errBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.busy, a.cancel = true, cancel
	a.st.Phase, a.st.Result = phase, nil
	return ctx, nil
}

func (a *App) finish(r *resultInfo) {
	a.mu.Lock()
	a.busy = false
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
	a.st.Move, a.st.Erase, a.st.Result = nil, nil, r
	if a.lib != nil {
		a.st.Phase = PhaseReady
	} else {
		a.st.Phase = PhasePhone
	}
	a.mu.Unlock()
	a.lookDrives() // 남은 공간과 옮긴 표시를 새로 한다
	if a.desk != nil {
		a.desk.Title("")
		a.desk.Attention()
	}
}

// Stop 은 지금 하는 일을 멈춘다. 다 받은 파일은 검사하고 남긴다.
func (a *App) Stop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancel != nil {
		a.cancel()
		if a.st.Move != nil {
			a.st.Move.Stopping = true
		}
	}
}

// Move 는 고른 사진을 외장하드로 옮긴다.
func (a *App) Move(ids []int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lib == nil {
		return errBusy
	}
	items := a.pick(ids)
	ctx, err := a.begin(PhaseMoving)
	if err != nil {
		return err
	}
	index := map[*library.Item]int{}
	var total int64
	for i, it := range a.lib.Items {
		index[it] = i
	}
	for _, it := range items {
		total += it.Size
	}
	a.st.Move = &moveInfo{Items: len(items), Total: total, Last: -1}
	d := *a.st.Drive
	a.log.Printf("옮기기 시작: %d개 %s → %s (%s)", len(items), size(total), a.root(), describe(&d))
	go a.move(ctx, items, index, d)
	return nil
}

func (a *App) move(ctx context.Context, items []*library.Item, index map[*library.Item]int, d drive.Drive) {
	awake := drive.KeepAwake()
	defer awake()
	began := time.Now()
	r := &resultInfo{Kind: "move", ByPhone: true}
	left := items
	var before int64 // 앞서 옮긴 양
	for {
		a.mu.Lock()
		phone, root := a.phone, filepath.Join(d.Root, a.st.Settings.Folder)
		opt := mover.Options{Root: root, KeepNames: a.st.Settings.KeepNames, FAT: d.TooBigForFAT, Log: a.log.Printf}
		ledger := mover.OpenLedger(root, phone.Device.UDID)
		a.mu.Unlock()
		m := mover.New(phone, ledger, opt)
		finished := map[*library.Item]bool{}
		m.OnItem = func(it *library.Item) {
			a.mu.Lock()
			defer a.mu.Unlock()
			finished[it] = true
			if it.Unseen {
				r.Unseen++
			}
			i := index[it]
			a.moved[i] = true
			a.st.MovedV++
			a.st.Move.Done++
			a.st.Move.Last = i
		}
		m.OnProgress = func(p mover.Progress) {
			a.set(func(s *state) {
				mv := s.Move
				mv.Bytes, mv.Total, mv.Speed, mv.Average, mv.Left, mv.Name = before+p.Bytes, before+p.Total, p.Speed, p.Average, p.Left.Seconds(), p.Name
				mv.Checking = p.Total > 0 && p.Bytes >= p.Total && p.Files < p.All
			})
			if all := before + p.Total; a.desk != nil && all > 0 {
				a.desk.Title(percent(before+p.Bytes, all) + " 옮기는 중")
			}
		}
		res, err := m.Run(ctx, left)
		r.Items += res.Items
		r.Bytes += res.Bytes
		r.Already += res.Already
		before += res.Bytes
		if res.ByStream > 0 {
			r.ByPhone = false
		}
		a.log.Printf("옮김: %d개 %s · 이미 있음 %d · 못 옮김 %d · %.1f초 · 초당 %s · 검사 아이폰 %d 받으면서 %d · %v",
			res.Items, size(res.Bytes), res.Already, len(res.Failures), res.Seconds, size(int64(float64(res.Bytes)/max(res.Seconds, 0.001))), res.ByPhone, res.ByStream, err)
		seen := map[*library.Item]bool{}
		for _, f := range res.Failures {
			if !seen[f.Item] {
				seen[f.Item] = true
				r.Failed++
				if len(r.Failures) < 200 {
					r.Failures = append(r.Failures, failInfo{Name: f.File, Reason: f.Reason})
				}
			}
		}
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			r.Stopped = true
			break
		}
		rest := left[:0:0]
		for _, it := range left {
			if !finished[it] && !seen[it] {
				rest = append(rest, it)
			}
		}
		left = rest // 앞서 옮긴 것은 빼고 이어서 한다
		var de *mover.ErrDisk
		if errors.As(err, &de) {
			if de.Kind != "gone" {
				r.Problem = de.Kind
				if r.Problem == "" {
					r.Problem = "disk"
				}
				break
			}
			if !a.waitDrive(ctx, &d) {
				r.Stopped = true
				break
			}
		} else if !a.waitPhone(ctx) {
			r.Stopped = true
			break
		}
		a.set(func(s *state) { s.Move.Wait = "" })
	}
	r.Seconds = time.Since(began).Seconds()
	if r.Seconds > 0.5 {
		r.Speed = float64(r.Bytes) / r.Seconds
	}
	a.finish(r)
}

func percent(done, total int64) string {
	n := int(float64(done) / float64(total) * 100)
	return itoa(min(n, 100)) + "%"
}

// waitPhone 은 케이블이 다시 꽂힐 때까지 기다린다. 사용자가 멈추면 거짓.
func (a *App) waitPhone(ctx context.Context) bool {
	a.log.Printf("아이폰이 다시 연결되기를 기다림")
	a.mu.Lock()
	want := a.phone.Device.UDID
	if a.thumbs != nil {
		a.thumbs.Close()
		a.thumbs = nil
	}
	a.st.Move.Wait, a.st.Move.Speed = "phone", 0
	a.mu.Unlock()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(700 * time.Millisecond):
		}
		found, _ := apple.Devices()
		for _, d := range found {
			if d.UDID != want {
				continue
			}
			p, err := apple.Open(d)
			if err == nil {
				if f, e := p.Files(10 * time.Second); e == nil {
					f.Close()
				} else {
					err = e
				}
			}
			switch apple.CodeOf(err) {
			case "":
				if err == nil {
					thumbs, _ := p.Files(20 * time.Second)
					a.mu.Lock()
					a.phone, a.thumbs = p, thumbs
					a.mu.Unlock()
					a.log.Printf("아이폰이 다시 연결됨")
					return true
				}
			case apple.Locked:
				a.set(func(s *state) { s.Move.Wait = "locked" })
			case apple.NotPaired:
				a.set(func(s *state) { s.Move.Wait = "trust" })
			}
		}
	}
}

// waitDrive 는 같은 외장하드가 다시 꽂힐 때까지 기다린다. 드라이브 문자가 바뀌어도 알아본다.
func (a *App) waitDrive(ctx context.Context, d *drive.Drive) bool {
	a.log.Printf("외장하드가 다시 연결되기를 기다림")
	a.set(func(s *state) { s.Move.Wait, s.Move.Speed = "drive", 0 })
	for {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(1000 * time.Millisecond):
		}
		for _, now := range drive.List() {
			if now.Serial == d.Serial {
				*d = now
				a.set(func(s *state) { c := now; s.Drive = &c })
				a.log.Printf("외장하드가 다시 연결됨: %s", now.Root)
				return true
			}
		}
	}
}

// ---------------------------------------------------------------- 지우기

// Erase 는 옮긴 사진을 아이폰에서 지운다. 외장하드에 복사본이 있는 것만 골라낸다.
func (a *App) Erase(ids []int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lib == nil || a.phone == nil || a.st.Drive == nil {
		return errBusy
	}
	ledger := mover.OpenLedger(a.root(), a.phone.Device.UDID)
	var items []*library.Item
	for _, it := range a.pick(ids) {
		if ledger.Moved(it) {
			items = append(items, it)
		}
	}
	if len(items) == 0 {
		return errors.New("지울 것이 없음")
	}
	ctx, err := a.begin(PhaseErasing)
	if err != nil {
		return err
	}
	a.st.Erase = &eraseInfo{Total: len(items)}
	phone, all := a.phone, a.lib.Items
	a.log.Printf("지우기 시작: %d개", len(items))
	go func() {
		awake := drive.KeepAwake()
		defer awake()
		began := time.Now()
		res, err := erase.Run(ctx, phone, all, items, ledger.Safe, func(found, done, total int) {
			a.set(func(s *state) {
				if total == 0 {
					total = len(items)
				}
				s.Erase = &eraseInfo{Found: found, Done: done, Total: total}
			})
		}, a.log.Printf)
		r := &resultInfo{Kind: "erase", Items: len(res.Gone), Unmatched: res.Unmatched, Uncopied: res.Uncopied, Refused: res.Refused, Edited: res.Edited, Seconds: time.Since(began).Seconds(), Stopped: ctx.Err() != nil}
		var e *erase.Error
		if errors.As(err, &e) {
			r.Problem = string(e.Reason)
		} else if err != nil && !r.Stopped {
			r.Problem = "phone"
		}
		for _, it := range res.Gone {
			r.Bytes += it.Size
		}
		a.log.Printf("지우기 끝: 지움 %d개 %s · 남겨 둠 %d · 복사 안 된 것이 딸림 %d · 거절 %d(편집한 사진 %d) · %.1f초 · %v", len(res.Gone), size(r.Bytes), res.Unmatched, res.Uncopied, res.Refused, res.Edited, r.Seconds, err)
		a.drop(res.Gone)
		a.finish(r)
	}()
	return nil
}

// drop 은 지운 사진을 목록에서 뺀다.
func (a *App) drop(gone []*library.Item) {
	if len(gone) == 0 {
		return
	}
	set := map[*library.Item]bool{}
	for _, it := range gone {
		set[it] = true
	}
	a.lookSpace(true)
	a.mu.Lock()
	defer a.mu.Unlock()
	lib := *a.lib
	lib.Items = nil
	info := *a.st.Library
	for _, it := range a.lib.Items {
		if !set[it] {
			lib.Items = append(lib.Items, it)
		} else {
			info.Bytes -= it.Size
			if it.Hidden {
				info.Hidden--
			}
		}
	}
	info.Count = len(lib.Items)
	info.V++
	a.lib, a.st.Library = &lib, &info
}

func systemName() string { return runtime.GOOS + " " + osVersion() }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}
