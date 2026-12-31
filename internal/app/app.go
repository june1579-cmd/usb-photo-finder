// Package app 은 화면과 일꾼들 사이에서 순서를 정한다. 화면은 /api/state 를 되풀이해 읽어 그린다.
package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"time"

	"movebox/internal/cloud"
	"movebox/internal/drive"
	"movebox/internal/erase"
	"movebox/internal/library"
	"movebox/internal/mover"
	"movebox/internal/outside"
	"movebox/internal/phone"
	"movebox/internal/shelf"
	"movebox/internal/signer"
)

// Version 은 빌드할 때 채운다.
var Version = "개발판"

// Phase 는 지금 화면에 보일 단계다.
type Phase string

const (
	PhaseApple   Phase = "apple"   // 아이폰은 꽂혔는데 이 PC 에 Apple 창구가 없음
	PhasePhone   Phase = "phone"   // 휴대폰을 기다림
	PhaseTrust   Phase = "trust"   // 아이폰의 '신뢰'를 기다림
	PhaseAllow   Phase = "allow"   // 갤럭시의 '허용'을 기다림
	PhaseLocked  Phase = "locked"  // 잠금 해제를 기다림
	PhaseReading Phase = "reading" // 목록을 읽는 중
	PhaseReady   Phase = "ready"
	PhaseMoving  Phase = "moving"
	PhaseErasing Phase = "erasing"
)

type phoneInfo struct {
	Kind    phone.Kind `json:"kind"`
	Name    string     `json:"name"`
	Model   string     `json:"model"`
	Version string     `json:"version"`
	Total   int64      `json:"total"`
	Free    int64      `json:"free"`
}

// plugged 는 지금 꽂혀 있는 휴대폰 하나다.
type plugged struct {
	ID   string     `json:"id"`
	Kind phone.Kind `json:"kind"`
	Name string     `json:"name"`
	On   bool       `json:"on"` // 지금 보고 있는 것
	open func() (handset, error)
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
	Wait     string  `json:"wait"`     // phone, trust, allow, locked, drive: 다시 연결되기를 기다림
	Stopping bool    `json:"stopping"` // 멈추는 중
	Checking bool    `json:"checking"` // 다 받고 마지막 검사 중
}

type failInfo struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type resultInfo struct {
	Kind     string            `json:"kind"` // move, erase
	Items    int               `json:"items"`
	Bytes    int64             `json:"bytes"`
	Seconds  float64           `json:"seconds"`
	Speed    float64           `json:"speed"`
	Already  int               `json:"already"`
	Stopped  bool              `json:"stopped"`
	Problem  string            `json:"problem"` // full, denied, gone, disk …
	Failures []failInfo        `json:"failures"`
	Failed   int               `json:"failed"`
	Unseen   int               `json:"unseen"`  // 편집한 결과를 볼 수 없어 원본만 옮긴 것
	ByPhone  bool              `json:"byPhone"` // 휴대폰이 계산한 값으로 검사함
	Why      map[erase.Why]int `json:"why"`     // 지우지 못한 까닭마다의 수
	Kept     []keptInfo        `json:"kept"`    // 지우지 못한 것들
}

// keptInfo 는 지우지 못한 것 하나다. 휴대폰에서 찾을 수 있게 이름과 찍은 시각을 알려 준다.
type keptInfo struct {
	Name string    `json:"name"`
	At   int64     `json:"at"`
	Why  erase.Why `json:"why"`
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
	Phones   []plugged     `json:"phones"` // 꽂혀 있는 휴대폰들
	Drives   []drive.Drive `json:"drives"`
	Drive    *drive.Drive  `json:"drive"`
	Folder   string        `json:"folder"` // 그 드라이브 안에서 사진을 넣을 폴더
	Reading  *readingInfo  `json:"reading"`
	Library  *libraryInfo  `json:"library"`
	MovedV   int           `json:"movedV"`
	Move     *moveInfo     `json:"move"`
	Erase    *eraseInfo    `json:"erase"`
	Result   *resultInfo   `json:"result"`
	Settings Settings      `json:"settings"`
	Starting bool          `json:"starting"` // Apple 기기 앱을 여는 중
	NoApple  bool          `json:"noApple"`  // 이 PC 에 Apple 창구가 없다. 아이폰을 꽂아도 보이지 않는다
	Counted  bool          `json:"counted"`  // 이미 옮긴 것을 다 셈
	Cloud    cloudInfo     `json:"cloud"`    // 아이폰 앱의 서버
}

// Desk 는 Windows 창이 해 주는 일이다.
type Desk interface {
	PickFolder(title, start string) string
	PickFiles(title, start string) []string
	Title(text string)
	Attention()                  // 끝났음을 알린다
	Tell(head, text string) bool // 시계 옆에 알림을 띄운다. 띄웠는지 돌려준다
	Paint(r, g, b uint8)
	Tray(on bool) // 시계 옆에 그림을 둔다. 창을 닫아도 서버가 켜져 있음을 보인다
}

// App 은 프로그램 하나다.
type App struct {
	log  *Log
	dir  string // 프로그램이 있는 폴더
	home string // 설정과 기록을 두는 폴더. 쓸 수 있으면 프로그램 폴더와 같다
	temp string
	desk Desk

	mu     sync.Mutex
	st     state
	phone  handset
	lib    *library.Library
	moved  []bool // 옮긴 것인지. 아직 세지 않았으면 nil
	ledger *mover.Ledger
	cancel context.CancelFunc // 지금 하는 일을 멈춘다
	busy   bool
	reread bool   // 목록을 다시 읽으라고 함
	want   string // 사용자가 고른 휴대폰
	quit   chan struct{}

	counting sync.Mutex
	counted  int
	seen     usbView
	spaceAt  time.Time // 휴대폰의 남은 자리를 마지막으로 물은 때
	making   chan struct{}
	pics     tally

	cloud     *cloud.Server
	gate      *outside.Gate
	serving   *drive.Drive // 서버로 쓰는 드라이브. 빠져 있으면 nil
	cloudSeen time.Time    // 화면에서 서버 쪽을 마지막으로 본 때
	saving    backupJob
	sign      signJob

	shelving sync.Mutex
	shelves  map[string]*shelf.Shelf // 드라이브마다 모든 파일의 목록
	tiles    *shelf.Pictures
}

// New 는 프로그램을 준비한다. dir 은 프로그램 폴더다.
func New(dir string) *App {
	h := home(dir)
	a := &App{log: openLog(h), dir: dir, home: h, temp: os.TempDir(), quit: make(chan struct{}), making: make(chan struct{}, 2)}
	a.log.crashes()
	a.sign.help = signer.New(filepath.Join(filepath.Dir(a.cloudHome()), "signer"), a.log.Printf)
	a.st = state{Phase: PhasePhone, Version: Version, Settings: loadSettings(h)}
	a.log.Printf("시작: 무브박스 %s · %s · %s · %s · %s", Version, systemName(), h, a.st.Settings.Lang, a.st.Settings.Theme)
	return a
}

// Start 는 휴대폰과 드라이브를 살피기 시작한다.
func (a *App) Start(desk Desk) {
	a.desk = desk
	go a.watchPhone()
	go a.watchDrives()
	go a.watchCloud()
	go a.watchSigned()
}

// Close 는 하던 일을 멈추고 끝낸다.
func (a *App) Close() {
	a.mu.Lock()
	if a.cancel != nil {
		a.cancel()
	}
	a.mu.Unlock()
	close(a.quit)
	a.backupAsked(cloud.BackupAsk{Do: "stop"})
	a.signLeave()
	a.cloudOff(true)
	for i := 0; i < 80 && a.Busy(); i++ { // 다 받은 파일의 검사를 마칠 틈을 준다
		time.Sleep(100 * time.Millisecond)
	}
	a.log.Printf("끝 · 작은 사진: 휴대폰에서 %d · 파일에서 만듦 %d · 없음 %d", a.pics.phone.Load(), a.pics.file.Load(), a.pics.none.Load())
}

// Busy 는 옮기거나 지우는 중인지 본다.
func (a *App) Busy() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.busy
}

// Color 는 창이 열리는 동안 보일 바탕색이다.
func (a *App) Color() (r, g, b uint8) {
	a.mu.Lock()
	defer a.mu.Unlock()
	t := Themes[themed(a.st.Settings.Theme)]
	return t.R, t.G, t.B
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

// recount 는 고른 폴더의 옮긴 기록을 읽고, 어떤 사진이 이미 옮겨졌는지 다시 센다.
func (a *App) recount() {
	a.counting.Lock()
	defer a.counting.Unlock()
	a.mu.Lock()
	lib, h, root := a.lib, a.phone, a.root()
	if lib == nil || a.busy {
		a.mu.Unlock()
		return
	}
	a.mu.Unlock()
	moved := make([]bool, len(lib.Items))
	n := 0
	var ledger *mover.Ledger
	if root != "" && h != nil {
		ledger = mover.OpenLedger(root, h.Key())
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
		a.log.Printf("이미 옮긴 것: %d / %d · %s", n, len(moved), root)
	}
	a.moved, a.counted, a.ledger = moved, n, ledger
	a.st.MovedV++
	a.st.Counted = true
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
	if a.busy || a.lib == nil || a.phone == nil || a.root() == "" || a.moved == nil {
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
	a.holdApp()
	a.touchShelves()
	a.lookDrives() // 남은 공간과 옮긴 표시를 새로 한다
	a.mu.Lock()
	if a.cloud != nil {
		a.cloud.Nudge() // 방금 옮긴 것도 앱에서 보이게 한다
	}
	a.mu.Unlock()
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

// Move 는 고른 사진을 고른 드라이브로 옮긴다.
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
	if err = a.keep(d); err != nil {
		a.log.Printf("설정을 적지 못함: %v", err)
	}
	a.log.Printf("옮기기 시작: %d개 %s → %s (%s)", len(items), size(total), a.root(), describe(&d))
	go a.move(ctx, items, index, d, a.st.Folder)
	return nil
}

// keep 은 한 번 쓴 드라이브와 폴더를 기억해, 다음에 언어를 바꿔도 같은 폴더에 이어서 옮기게 한다. a.mu 를 쥔 채 부른다.
func (a *App) keep(d drive.Drive) error {
	a.st.Settings.Serial = d.Serial
	a.st.Settings.Folders[d.Serial+"|"+string(a.kind())] = a.st.Folder
	return a.st.Settings.save(a.home)
}

func (a *App) move(ctx context.Context, items []*library.Item, index map[*library.Item]int, d drive.Drive, folder string) {
	awake := drive.KeepAwake()
	defer awake()
	a.holdApp() // 아이폰 앱이 같은 사진을 한꺼번에 보내지 않게 한다
	began := time.Now()
	r := &resultInfo{Kind: "move", ByPhone: true}
	left := items
	var before int64 // 앞서 옮긴 양
	stuck := 0       // 하나도 옮기지 못한 채 끊긴 횟수
	suffix := a.Say("moving")
	for {
		a.mu.Lock()
		h, root := a.phone, filepath.Join(d.Root, folder)
		opt := mover.Options{Root: root, KeepNames: a.st.Settings.KeepNames, English: a.st.Settings.Lang == "en", FAT: d.TooBigForFAT, Log: a.log.Printf}
		ledger := mover.OpenLedger(root, h.Key())
		a.ledger = ledger
		a.mu.Unlock()
		m := mover.New(h, ledger, opt)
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
				a.desk.Title(percent(before+p.Bytes, all) + suffix)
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
		a.log.Printf("옮김: %d개 %s · 이미 있음 %d · 못 옮김 %d · %.1f초 · 초당 %s · 검사 휴대폰 %d 받으면서 %d · %s · %v",
			res.Items, size(res.Bytes), res.Already, len(res.Failures), res.Seconds, size(int64(float64(res.Bytes)/max(res.Seconds, 0.001))), res.ByPhone, res.ByStream, res.Detail, err)
		seen := map[*library.Item]bool{}
		for _, f := range res.Failures {
			if !seen[f.Item] {
				seen[f.Item] = true
				r.fail(f.File, f.Reason)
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
		if stuck++; res.Items > 0 {
			stuck = 0
		}
		if stuck >= 3 && len(left) > 0 { // 같은 파일에서 자꾸 끊긴다. 그것만 두고 다음으로 간다
			a.log.Printf("자꾸 끊겨 건너뜀: %s", left[0].Key)
			r.fail(left[0].Name, "read")
			left, stuck = left[1:], 0
			if len(left) == 0 {
				break
			}
		}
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

func (r *resultInfo) fail(name, reason string) {
	r.Failed++
	if len(r.Failures) < 200 {
		r.Failures = append(r.Failures, failInfo{Name: name, Reason: reason})
	}
}

func percent(done, total int64) string {
	return strconv.Itoa(min(int(float64(done)/float64(total)*100), 100)) + "%"
}

// waitDrive 는 같은 드라이브가 다시 나타날 때까지 기다린다. 드라이브 문자가 바뀌어도 알아본다.
func (a *App) waitDrive(ctx context.Context, d *drive.Drive) bool {
	a.log.Printf("드라이브가 다시 연결되기를 기다림: %s", describe(d))
	a.mu.Lock()
	a.st.Move.Wait, a.st.Move.Speed = "drive", 0
	places := slices.Clone(a.st.Settings.Places)
	a.mu.Unlock()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(1000 * time.Millisecond):
		}
		for _, now := range drive.List(places) {
			if now.Same(*d) {
				*d = now
				a.set(func(s *state) { c := now; s.Drive = &c })
				a.log.Printf("드라이브가 다시 연결됨: %s", now.Root)
				return true
			}
		}
	}
}

// ---------------------------------------------------------------- 지우기

// Erase 는 옮긴 사진을 휴대폰에서 지운다. 복사본이 있는 것만 골라낸다.
func (a *App) Erase(ids []int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lib == nil || a.phone == nil || a.root() == "" {
		return errBusy
	}
	ledger := mover.OpenLedger(a.root(), a.phone.Key())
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
	h, all := a.phone, a.lib.Items
	a.log.Printf("지우기 시작: %d개", len(items))
	go func() {
		awake := drive.KeepAwake()
		defer awake()
		began := time.Now()
		res, err := h.Erase(ctx, all, items, ledger.Safe, func(found, done, total int) {
			a.set(func(s *state) {
				if total == 0 {
					total = len(items)
				}
				s.Erase = &eraseInfo{Found: found, Done: done, Total: total}
			})
		}, a.log.Printf)
		r := &resultInfo{Kind: "erase", Items: len(res.Gone), Why: map[erase.Why]int{}, Seconds: time.Since(began).Seconds(), Stopped: ctx.Err() != nil}
		slices.SortStableFunc(res.Kept, func(a, b erase.Kept) int { return a.Item.Wall.Compare(b.Item.Wall) })
		a.mu.Lock()
		for _, k := range res.Kept {
			if r.Why[k.Why]++; len(r.Kept) < 500 {
				r.Kept = append(r.Kept, keptInfo{k.Item.Name, k.Item.Wall.Unix(), k.Why})
			}
			if k.Why == erase.Refused { // 지우다 만 것은 케이블을 다시 꽂을 때까지 보이지 않는다. 다시 누르면 그렇게 알려 준다
				k.Item.Tried |= library.PartOriginal
			}
		}
		a.mu.Unlock()
		var e *erase.Error
		if errors.As(err, &e) {
			r.Problem = string(e.Reason)
		} else if err != nil && !r.Stopped {
			r.Problem = "phone"
		}
		for _, it := range res.Gone {
			r.Bytes += it.Size
		}
		a.log.Printf("지우기 끝: 지움 %d개 %s · 남음 %d개 %v · %.1f초 · %v", len(res.Gone), size(r.Bytes), len(res.Kept), r.Why, r.Seconds, err)
		a.drop(res.Gone, r.Why[erase.Covered] > 0)
		a.finish(r)
	}()
	return nil
}

// drop 은 지운 사진을 목록에서 뺀다. learnt 는 지울 수 없는 것이 있음을 알게 되어 표시를 새로 해야 하는지다.
func (a *App) drop(gone []*library.Item, learnt bool) {
	if len(gone) == 0 && !learnt {
		return
	}
	set := map[*library.Item]bool{}
	for _, it := range gone {
		set[it] = true
	}
	a.lookSpace(true)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lib == nil || a.st.Library == nil {
		return
	}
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
