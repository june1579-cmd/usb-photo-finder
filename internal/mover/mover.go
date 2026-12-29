// Package mover 는 휴대폰의 사진을 고른 드라이브로 옮긴다.
//
// 빠르게: 답을 기다리지 않고 여러 조각을 겹쳐 청해 케이블이 쉬지 않게 하고, 다음 파일을 미리 열어 둔다.
// 아이폰은 창구를 여러 개 열어 나눠 받으면 더 빠를 때가 있어, 큰 파일로 재어 보고 가장 빠른 갈래 수를 쓴다.
// 안전하게: 다 받은 파일은 디스크에서 다시 읽어 휴대폰이 직접 계산한 값(없으면 받으면서 계산한 값)과 견준 뒤에야 제 이름을 붙이고 기록한다.
package mover

import (
	"bytes"
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"movebox/internal/drive"
	"movebox/internal/library"
	"movebox/internal/phone"
)

const (
	chunk      = 1 << 20   // 한 번에 청하는 크기
	depth      = 6         // 창구 하나에 답을 기다리지 않고 겹쳐 보내는 조각 수
	buffers    = 128       // 디스크가 바쁠 때 메모리에 쌓아 두는 조각 수
	verifyEach = 64 << 20  // 이만큼 적을 때마다 모아서 다시 읽는다. 파일마다 오가면 하드디스크 머리가 바빠 느려진다
	partExt    = ".moving" // 받는 중인 파일
)

var editedMarks = []string{"_편집본", "_edited"} // 편집한 모습에 붙이는 말. 언어를 바꿔도 앞서 옮긴 것을 알아본다

func trimEdited(stem string) string {
	for _, m := range editedMarks {
		stem = strings.TrimSuffix(stem, m)
	}
	return stem
}

// Phone 은 파일 창구를 열어 주는 휴대폰이다.
type Phone interface {
	Port(patience time.Duration) (phone.Port, error)
	Traits() phone.Traits
}

// Options 는 옮기는 방법이다.
type Options struct {
	Root      string // 사진을 넣을 폴더
	English   bool   // 편집본에 붙이는 말을 영어로 쓴다
	KeepNames bool   // 참이면 원래 이름만, 거짓이면 앞에 찍은 날짜와 시각을 붙인다
	FAT       func(size int64) bool
	Log       func(format string, args ...any)
}

// Failure 는 옮기지 못한 사진 하나다.
type Failure struct {
	Item   *library.Item
	File   string
	Reason string // missing, changed, toobig, mismatch, read
}

// Progress 는 옮기는 동안의 모습이다.
type Progress struct {
	Bytes   int64  // 받은 양
	Total   int64  // 받을 양
	Files   int    // 검사까지 마친 파일 수
	All     int    // 옮길 파일 수
	Name    string // 지금 받는 파일
	Speed   float64
	Average float64
	Left    time.Duration
	Waiting bool // 외장하드가 따라오기를 기다리는 중
}

// Result 는 한 번 옮긴 결과다.
type Result struct {
	Items    int
	Bytes    int64
	Already  int // 외장하드에 이미 같은 파일이 있어 다시 받지 않은 사진
	Failures []Failure
	Seconds  float64
	ByPhone  int    // 휴대폰이 계산한 값과 견준 파일 수
	ByStream int    // 받으면서 계산한 값과 견준 파일 수
	Detail   string // 어디서 시간이 걸렸는지(기록에 남긴다)
}

type task struct {
	item  *library.Item
	file  library.File
	rel   string // 외장하드 안의 자리
	sum   hash.Hash
	disk  hash.Hash
	back  int64 // 디스크에서 다시 읽은 자리
	wrote int64
	phone chan []byte // 아이폰이 계산한 값(못 하면 nil)
	bad   string      // 잘못된 까닭
	seen  int64       // 진행률에 넣은 양
	first []byte      // 처음 받았을 때 디스크에 적힌 값
	twin  string      // 이름과 크기가 같은 파일이 이미 있는 자리. 다 받아 보고 같으면 그것을 쓴다
	width int         // 몇 갈래로 받는지
}

// Mover 는 옮기기 한 번이다.
type Mover struct {
	opt    Options
	phone  Phone
	traits phone.Traits
	ledger *Ledger

	OnProgress func(Progress)
	OnItem     func(it *library.Item) // 사진 하나의 모든 파일이 검사를 통과했을 때

	got     atomic.Int64
	total   int64
	files   atomic.Int64
	all     int
	name    atomic.Value
	waiting atomic.Bool
	left    map[*library.Item]int
	result  Result
	noHash  atomic.Bool
	tune    tuner
	spent   struct{ phone, disk, write, check atomic.Int64 } // 기다리거나 일한 시간(나노초)
	checked atomic.Int64                                     // 다시 읽은 양
}

// ErrDisk 는 외장하드 쪽 문제다. Kind 는 drive.Kind 의 값.
type ErrDisk struct {
	Kind string
	Err  error
}

func (e *ErrDisk) Error() string { return "외장하드: " + e.Err.Error() }
func (e *ErrDisk) Unwrap() error { return e.Err }

func disk(err error) error { return &ErrDisk{Kind: drive.Kind(err), Err: err} }

// New 는 옮기기를 준비한다.
func New(p Phone, ledger *Ledger, opt Options) *Mover {
	if opt.Log == nil {
		opt.Log = func(string, ...any) {}
	}
	m := &Mover{opt: opt, phone: p, traits: p.Traits(), ledger: ledger, left: map[*library.Item]int{}}
	m.traits.Lanes, m.traits.Ahead = max(m.traits.Lanes, 1), max(m.traits.Ahead, 1)
	m.noHash.Store(!m.traits.Hash)
	return m
}

// Run 은 items 를 차례로 옮긴다. 이미 옮긴 파일은 건너뛰므로, 끊긴 뒤에 같은 목록으로 다시 부르면 이어서 한다.
func (m *Mover) Run(ctx context.Context, items []*library.Item) (result Result, err error) {
	began := time.Now()
	defer func() {
		m.result.Seconds = time.Since(began).Seconds()
		result = m.result
	}()
	defer m.ledger.Close()
	m.ledger.refresh()

	files, err := m.phone.Port(30 * time.Second)
	if err != nil {
		return m.result, err
	}
	lanes := []phone.Port{files}
	defer func() {
		for _, l := range lanes {
			l.Close()
		}
	}()
	for len(lanes) < m.traits.Lanes {
		l, err := m.phone.Port(30 * time.Second)
		if err != nil {
			m.opt.Log("갈래를 %d개만 엶: %v", len(lanes), err)
			break
		}
		lanes = append(lanes, l)
	}
	m.tune.max = len(lanes)
	hasher := files
	if m.traits.Hash {
		if hasher, err = m.phone.Port(15 * time.Minute); err != nil { // 검사값은 다른 연결로 받는다. 큰 동영상은 계산에 시간이 걸린다
			return m.result, err
		}
		defer hasher.Close()
		m.trial(files, hasher, items)
	}

	tasks, err := m.plan(items, hasher)
	if err != nil {
		return m.result, err
	}
	for _, t := range tasks {
		m.total += t.file.Size
	}
	m.all = len(tasks)
	stop := m.report()
	defer stop()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { // 멈추면 기다리던 답도 바로 끝낸다
		<-ctx.Done()
		for _, l := range lanes {
			l.Close()
		}
		hasher.Close()
	}()

	again, err := m.pass(ctx, lanes, hasher, tasks, !m.traits.ReadAt)
	if err == nil && len(again) > 0 { // 검사에 걸린 것은 가장 단순한 방법으로 한 번 더 받는다
		for _, t := range again {
			m.opt.Log("다시 받음: %s (%s)", t.file.Path, t.bad)
			m.got.Add(-t.seen)
			t.sum, t.disk, t.back, t.wrote, t.seen, t.bad, t.width = nil, nil, 0, 0, 0, "", 0
			t.phone = make(chan []byte, 1)
		}
		again, err = m.pass(ctx, lanes[:1], hasher, again, true)
		if err == nil {
			for _, t := range again {
				m.fail(t, t.bad)
			}
		}
	}
	m.result.Detail = m.detail(time.Since(began))
	return m.result, err
}

// detail 은 어디서 시간이 걸렸는지 한 줄로 적는다. 느릴 때 까닭을 찾는 데 쓴다.
func (m *Mover) detail(all time.Duration) string {
	part := func(n int64) int { return int(100 * float64(n) / float64(max(all, 1))) }
	rate := func(bytes, nanos int64) float64 { return float64(bytes) / 1e6 / max(float64(nanos)/1e9, .001) }
	return fmt.Sprintf("휴대폰 기다림 %d%% · 드라이브 기다림 %d%% · 적기 초당 %.0fMB · 다시 읽기 초당 %.0fMB · %s",
		part(m.spent.phone.Load()), part(m.spent.disk.Load()), rate(m.got.Load(), m.spent.write.Load()), rate(m.checked.Load(), m.spent.check.Load()), m.tune.String())
}

// trial 은 작은 파일 하나를 받아, 아이폰이 계산한 검사값이 우리가 아는 방식과 같은지 미리 본다.
// 다른 방식이면 멀쩡한 파일을 모두 틀렸다고 할 수 있으므로 쓰지 않는다.
func (m *Mover) trial(files, hasher phone.Port, items []*library.Item) {
	var small *library.File
	for _, it := range items {
		for i := range it.Files {
			if f := &it.Files[i]; f.Size > 0 && f.Size <= 4<<20 && (small == nil || f.Size < small.Size) {
				small = f
			}
		}
	}
	if small == nil {
		return
	}
	h := sha1.New()
	if fetch(files, small.Path, small.Size, h) != nil {
		return
	}
	sum, err := hasher.Hash(small.Path)
	if phone.CodeOf(err) != "" || phone.IsMissing(err) {
		return
	}
	if err != nil || !bytes.Equal(sum, h.Sum(nil)) {
		m.opt.Log("아이폰의 검사값을 쓰지 않습니다(%v). 받으면서 계산한 값으로 검사합니다", err)
		m.noHash.Store(true)
	}
}

// fetch 는 작은 파일 하나를 차례로 읽는다.
func fetch(p phone.Port, key string, size int64, w io.Writer) error {
	c, err := p.OpenCall(key)
	if err != nil {
		return err
	}
	h, err := c.Handle()
	if err != nil {
		return err
	}
	defer p.CloseCall(h)
	buf := make([]byte, chunk)
	for done := int64(0); done < size; {
		c, err := p.ReadCall(h, buf[:min(chunk, size-done)])
		if err != nil {
			return err
		}
		body, err := c.Wait()
		if err != nil {
			return err
		}
		if len(body) == 0 {
			return io.ErrUnexpectedEOF
		}
		if _, err = w.Write(body); err != nil {
			return err
		}
		done += int64(len(body))
	}
	return nil
}

func (m *Mover) fail(t *task, reason string) {
	m.opt.Log("옮기지 못함: %s (%s)", t.file.Path, reason)
	m.got.Add(t.file.Size - t.seen)
	t.seen = t.file.Size
	m.result.Failures = append(m.result.Failures, Failure{Item: t.item, File: path.Base(t.file.Path), Reason: reason})
	m.left[t.item] = -1 << 30
}

// plan 은 파일마다 외장하드의 자리를 정하고, 이미 있는 것을 뺀다.
func (m *Mover) plan(items []*library.Item, hasher phone.Port) ([]*task, error) {
	var tasks []*task
	claimed := map[string]bool{}
	swept := map[string]bool{}
	for _, it := range items {
		var need []library.File
		for _, f := range it.Files {
			if _, ok := m.ledger.find(f); !ok {
				need = append(need, f)
			}
		}
		if len(need) == 0 {
			m.result.Already++
			if m.OnItem != nil {
				m.OnItem(it)
			}
			continue
		}
		if m.opt.FAT != nil {
			big := false
			for _, f := range need {
				big = big || m.opt.FAT(f.Size)
			}
			if big {
				m.fail(&task{item: it, file: need[0], seen: need[0].Size}, "toobig")
				continue
			}
		}
		dir, stem := it.Wall.Format("2006-01"), m.stem(it)
		for _, f := range it.Files { // 지난번에 일부만 옮겼으면 그때의 이름을 따라 짝을 맞춘다
			if rec, ok := m.ledger.find(f); ok {
				d, n := slashSplit(rec.To)
				dir, stem = d, trimEdited(strings.TrimSuffix(n, path.Ext(n)))
				break
			}
		}
		if !swept[dir] {
			swept[dir] = true
			m.sweep(dir)
		}
		var picked []*task
		for n := 1; ; n++ { // 사진 하나의 파일들은 늘 같은 이름을 쓴다
			try := stem
			if n > 1 {
				try = fmt.Sprintf("%s (%d)", stem, n)
			}
			picked = picked[:0]
			clash := false
			for _, f := range need {
				if _, ok := m.ledger.find(f); ok { // 바로 앞에서 같은 파일로 확인됨
					continue
				}
				rel := dir + "/" + try + m.suffix(f)
				size, there := m.ledger.existing(rel)
				switch {
				case claimed[strings.ToLower(rel)]:
					clash = true
				case there && size == f.Size && m.same(hasher, f, rel): // 기록은 없지만 같은 파일이 이미 있다
				case there && size == f.Size && !m.traits.Hash: // 검사값을 모르는 휴대폰. 받아 보고 같으면 있던 것을 쓴다
					picked = append(picked, &task{item: it, file: f, rel: rel, twin: rel, phone: make(chan []byte, 1)})
				case there:
					clash = true
				default:
					picked = append(picked, &task{item: it, file: f, rel: rel, phone: make(chan []byte, 1)})
				}
			}
			if hasher.Err() != nil {
				return nil, hasher.Err()
			}
			if !clash {
				break
			}
		}
		if len(picked) == 0 {
			m.result.Already++
			if m.OnItem != nil {
				m.OnItem(it)
			}
			continue
		}
		for _, t := range picked {
			claimed[strings.ToLower(t.rel)] = true
		}
		m.left[it] = len(picked)
		tasks = append(tasks, picked...)
	}
	return tasks, nil
}

// existing 은 외장하드에 그 이름의 파일이 있는지 본다.
func (l *Ledger) existing(rel string) (int64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	dir, name := slashSplit(rel)
	size, ok := l.folder(dir)[strings.ToLower(name)]
	return size, ok
}

// sweep 은 지난번에 받다 만 파일을 치운다.
func (m *Mover) sweep(dir string) {
	folder := filepath.Join(m.opt.Root, filepath.FromSlash(dir))
	entries, _ := os.ReadDir(folder)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), partExt) && !e.IsDir() {
			os.Remove(filepath.Join(folder, e.Name()))
		}
	}
}

// same 은 이름과 크기가 같은 외장하드의 파일이 아이폰의 원본과 정말 같은지 검사값으로 견준다. 같으면 기록에 올린다.
func (m *Mover) same(hasher phone.Port, f library.File, rel string) bool {
	if m.noHash.Load() {
		return false
	}
	want, err := hasher.Hash(f.Path)
	if err != nil {
		if phone.CodeOf(err) == "" {
			m.noHash.Store(true)
		}
		return false
	}
	h := sha1.New()
	if drive.ReadBack(filepath.Join(m.opt.Root, filepath.FromSlash(rel)), 0, f.Size, h) != nil || !bytes.Equal(h.Sum(nil), want) {
		return false
	}
	return m.ledger.add(f.Path, f.Size, want, rel, "phone") == nil
}

func (m *Mover) stem(it *library.Item) string {
	name := clean(strings.TrimSuffix(it.Name, path.Ext(it.Name)))
	if m.opt.KeepNames || strings.Contains(name, it.Wall.Format("20060102")) || strings.Contains(name, it.Wall.Format("2006-01-02")) { // 갤럭시는 이름에 이미 찍은 날짜가 있다
		return name
	}
	return it.Wall.Format("20060102_150405") + "_" + name
}

func (m *Mover) suffix(f library.File) string {
	ext := path.Ext(f.Path)
	if f.Role == library.Edited || f.Role == library.EditedVideo {
		mark := editedMarks[0]
		if m.opt.English {
			mark = editedMarks[1]
		}
		return mark + strings.ToUpper(ext)
	}
	return ext
}

// clean 은 Windows 에서 쓸 수 없는 글자를 뺀다.
func clean(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimRight(name, ". ")
	if len([]rune(name)) > 120 {
		name = string([]rune(name)[:120])
	}
	switch strings.ToUpper(name) {
	case "", "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "LPT1", "LPT2", "LPT3":
		name = "_" + name
	}
	return name
}

// 받는 쪽에서 적는 쪽으로 넘기는 것
type piece struct {
	t    *task
	call *phone.Call
	buf  []byte
	want int
	end  bool   // 이 파일은 여기까지
	bad  string // 열지 못했거나 읽지 못한 까닭
}

// pass 는 tasks 를 한 차례 받아 적고 검사한다. 다시 받아야 할 것들을 돌려준다.
func (m *Mover) pass(ctx context.Context, lanes []phone.Port, hasher phone.Port, tasks []*task, simple bool) (again []*task, err error) {
	if len(tasks) == 0 {
		return nil, nil
	}
	if !simple && !readsAt(lanes[0], tasks[0]) {
		m.opt.Log("자리 지정 읽기를 쓸 수 없어 차례로 읽습니다")
		simple = true
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	pool := make(chan []byte, buffers)
	for i := 0; i < buffers; i++ {
		pool <- nil // 쓸 때 만든다
	}
	take := func() []byte {
		select {
		case b := <-pool:
			if b == nil {
				b = make([]byte, chunk)
			}
			return b[:chunk]
		default:
		}
		m.waiting.Store(true) // 드라이브가 느려 메모리가 다 찼다
		began := time.Now()
		defer func() {
			m.waiting.Store(false)
			m.spent.disk.Add(int64(time.Since(began)))
		}()
		select {
		case b := <-pool:
			if b == nil {
				b = make([]byte, chunk)
			}
			return b[:chunk]
		case <-ctx.Done():
			return nil
		}
	}

	sent := make(chan piece, depth*len(lanes)) // 보내 놓고 답을 기다리는 조각들. 길이가 겹쳐 보내는 수를 정한다
	ready := make(chan piece, buffers+64)      // 받은 조각들
	hashing := make(chan *task, len(tasks))

	var wg sync.WaitGroup
	wg.Add(3)
	go func() { // 청하기
		defer wg.Done()
		defer close(sent)
		defer close(hashing)
		if err := m.request(ctx, lanes, tasks, simple, take, sent, hashing); err != nil {
			cancel(err) // 청하지도 못했으면 남은 것을 두고 조용히 끝내지 않는다
		}
	}()
	go func() { // 받기
		defer wg.Done()
		defer close(ready)
		var watch lap
		var noted *task // 까닭은 파일마다 한 번만 적는다
		notes := 0
		for p := range sent {
			if p.call != nil {
				began := time.Now()
				body, err := p.call.Wait()
				m.spent.phone.Add(int64(time.Since(began)))
				if phone.CodeOf(err) != "" {
					cancel(err)
				}
				watch.note(m, p)
				switch {
				case err != nil:
					p.bad = "read"
					if phone.IsMissing(err) {
						p.bad = "missing"
					}
					if noted != p.t && notes < 30 {
						noted, notes = p.t, notes+1
						m.opt.Log("읽지 못함: %s (%v)", p.t.file.Path, err)
					}
				case len(body) != p.want:
					p.bad = "changed"
				}
				m.got.Add(int64(p.want))
				p.t.seen += int64(p.want)
			}
			if ctx.Err() != nil { // 멈춘 뒤에는 아무것도 넘기지 않는다. 하나라도 빠진 채 다음 것이 가면 안 된다
				continue
			}
			select {
			case ready <- p:
			case <-ctx.Done():
			}
		}
	}()
	go func() { // 휴대폰에게 원본의 검사값을 계산하게 하기
		defer wg.Done()
		for t := range hashing {
			var sum []byte
			if !m.noHash.Load() && ctx.Err() == nil && t.file.Size > 0 {
				var err error
				if sum, err = hasher.Hash(t.file.Path); err != nil {
					sum = nil
					if phone.CodeOf(err) == "" && !phone.IsMissing(err) {
						m.opt.Log("아이폰이 검사값을 계산하지 못합니다(%v). 받으면서 계산한 값으로 검사합니다", err)
						m.noHash.Store(true)
					}
				}
			}
			t.phone <- sum
		}
	}()

	w := &writer{m: m, ctx: ctx}
	err = w.run(ready, pool)
	if err != nil {
		cancel(err)
	}
	for range ready { // 남은 조각을 흘려보내 다른 일꾼들이 끝나게 한다
	}
	wg.Wait()
	if err == nil {
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		}
	}
	return w.again, err
}

// readsAt 은 이 휴대폰이 자리 지정 읽기를 아는지 미리 물어본다.
func readsAt(p phone.Port, t *task) bool {
	if t.file.Size == 0 {
		return true
	}
	c, err := p.OpenCall(t.file.Path)
	if err != nil {
		return true
	}
	h, err := c.Handle()
	if err != nil {
		return true // 파일 하나의 문제다
	}
	defer p.CloseCall(h)
	n := min(t.file.Size, 16)
	r, err := p.ReadAtCall(h, 0, make([]byte, n))
	if err != nil {
		return true
	}
	body, err := r.Wait()
	return phone.CodeOf(err) != "" || (err == nil && int64(len(body)) == n)
}

// seat 는 창구 하나에 열어 둔 파일이다.
type seat struct {
	port phone.Port
	call *phone.Call
}

// request 는 파일을 차례로 청한다. 휴대폰과 이야기할 수 없게 되면 그 까닭을 돌려준다.
func (m *Mover) request(ctx context.Context, lanes []phone.Port, tasks []*task, simple bool, take func() []byte, sent chan<- piece, hashing chan<- *task) error {
	put := func(p piece) bool {
		select {
		case sent <- p:
			return true
		case <-ctx.Done():
			return false
		}
	}
	turn, notes := 0, 0
	open := func(t *task) (seats []seat, err error) { // 큰 파일은 여러 창구로 나눠 받고, 작은 파일은 창구를 번갈아 쓴다
		t.width = 1
		if !simple && t.file.Size > 4*chunk {
			t.width = m.tune.pick(t.file.Size)
		}
		for i := range t.width {
			lane := i
			if t.width == 1 && m.tune.best() > 1 {
				lane = turn % m.tune.best()
			}
			c, err := lanes[lane%len(lanes)].OpenCall(t.file.Path)
			if err != nil {
				return nil, err
			}
			seats = append(seats, seat{lanes[lane%len(lanes)], c})
		}
		turn++
		return seats, nil
	}
	opened := make([][]seat, 0, m.traits.Ahead)
	next := 0
	for i, t := range tasks {
		for next < len(tasks) && next-i < m.traits.Ahead {
			seats, err := open(tasks[next])
			if err != nil {
				return err
			}
			opened = append(opened, seats)
			next++
		}
		seats := opened[0]
		opened = opened[1:]
		handles := make([]uint64, len(seats))
		var err error
		for k, s := range seats {
			var e error
			if handles[k], e = s.call.Handle(); e != nil && err == nil {
				err = e
			}
		}
		if err != nil {
			if phone.CodeOf(err) != "" {
				return err
			}
			reason := "read"
			if phone.IsMissing(err) {
				reason = "missing"
			}
			if notes++; notes <= 30 {
				m.opt.Log("열지 못함: %s (%v)", t.file.Path, err)
			}
			for k, s := range seats {
				if handles[k] != 0 {
					s.port.CloseCall(handles[k])
				}
			}
			t.phone <- nil
			if !put(piece{t: t, end: true, bad: reason}) {
				return nil
			}
			continue
		}
		m.name.Store(path.Base(t.file.Path))
		hashing <- t
		for off, k := int64(0), 0; off < t.file.Size; off, k = off+chunk, k+1 {
			buf := take()
			if buf == nil {
				return nil
			}
			n := int(min(chunk, t.file.Size-off))
			s, h := seats[k%len(seats)], handles[k%len(seats)]
			var call *phone.Call
			if simple {
				if call, err = s.port.ReadCall(h, buf[:n]); err == nil && !m.traits.Queue {
					<-call.Done() // 다음 자리는 이번 답이 온 뒤에 정해진다
				}
			} else {
				call, err = s.port.ReadAtCall(h, off, buf[:n])
			}
			if err != nil {
				return err
			}
			if !put(piece{t: t, call: call, buf: buf, want: n}) {
				return nil
			}
		}
		for k, s := range seats {
			s.port.CloseCall(handles[k])
		}
		if !put(piece{t: t, end: true}) {
			return nil
		}
	}
	return nil
}

// writer 는 디스크를 혼자 맡는다. 적기와 다시 읽기를 번갈아 해서 하드디스크 머리가 오가는 일을 줄인다.
type writer struct {
	m     *Mover
	ctx   context.Context
	cur   *task
	f     *os.File
	batch []*task // 아직 다시 읽어 보지 않은 부분이 있는 파일들
	since int64   // 지난번 다시 읽은 뒤에 적은 양
	again []*task
}

func (w *writer) path(t *task, part bool) string {
	p := filepath.Join(w.m.opt.Root, filepath.FromSlash(t.rel))
	if part {
		p += partExt
	}
	return p
}

func (w *writer) run(ready <-chan piece, pool chan<- []byte) (err error) {
	defer func() { // 받다 만 파일을 치운다
		w.drop()
		for _, t := range w.batch {
			os.Remove(w.path(t, true))
		}
		w.m.ledger.sync()
	}()
	for {
		var p piece
		var ok bool
		select {
		case p, ok = <-ready:
		case <-w.ctx.Done(): // 멈추라고 하면 다 받은 파일까지만 검사하고 끝낸다
			return w.finish()
		}
		if !ok {
			return w.finish()
		}
		if p.t.bad == "" {
			p.t.bad = p.bad
		}
		if w.cur != p.t {
			if err = w.begin(p.t); err != nil {
				return err
			}
		}
		if p.buf != nil {
			if p.t.bad == "" {
				began := time.Now()
				if _, err = w.f.Write(p.buf[:p.want]); err != nil {
					return disk(err)
				}
				w.m.spent.write.Add(int64(time.Since(began)))
				p.t.sum.Write(p.buf[:p.want])
				p.t.wrote += int64(p.want)
				w.since += int64(p.want)
			}
			pool <- p.buf
		}
		if p.end {
			if err = w.end(p.t); err != nil {
				return err
			}
		}
		if w.since >= verifyEach {
			if err = w.verify(); err != nil {
				return err
			}
		}
	}
}

func (w *writer) begin(t *task) error {
	w.cur = t
	t.sum, t.disk = sha1.New(), sha1.New()
	name := w.path(t, true)
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return disk(err)
	}
	f, err := os.OpenFile(name, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return disk(err)
	}
	w.f = f
	if t.file.Size > 0 { // 자리를 미리 잡아 두면 조각나지 않고, 모자라면 바로 안다
		if err = f.Truncate(t.file.Size); err != nil {
			return disk(err)
		}
	}
	return nil
}

func (w *writer) end(t *task) error {
	err := w.f.Close()
	w.f = nil
	w.cur = nil
	if err != nil {
		return disk(err)
	}
	if t.bad == "" && t.wrote != t.file.Size {
		t.bad = "changed"
	}
	if t.bad != "" {
		os.Remove(w.path(t, true))
		if t.bad == "missing" {
			w.m.fail(t, t.bad)
		} else {
			w.again = append(w.again, t)
		}
		return nil
	}
	w.batch = append(w.batch, t)
	return nil
}

func (w *writer) finish() error {
	w.drop()
	return w.verify()
}

// drop 은 지금 받던 파일을 버린다.
func (w *writer) drop() {
	if w.f != nil {
		w.f.Close()
		os.Remove(w.path(w.cur, true))
		w.f, w.cur = nil, nil
	}
}

// verify 는 적은 것을 디스크에서 다시 읽어 견준다. 아직 받는 중인 큰 파일도 적은 데까지는 미리 읽어 둔다.
func (w *writer) verify() error {
	w.since = 0
	for len(w.batch) > 0 {
		t := w.batch[0]
		if err := w.reread(t, t.file.Size-t.back); err != nil {
			return disk(err)
		}
		t.back = t.file.Size
		if err := w.settle(t); err != nil {
			return err
		}
		w.batch = w.batch[1:]
	}
	if w.cur != nil && w.f != nil && w.cur.bad == "" {
		if n := w.cur.wrote - w.cur.wrote%chunk - w.cur.back; n > 0 {
			if err := w.reread(w.cur, n); err != nil {
				return disk(err)
			}
			w.cur.back += n
		}
	}
	w.m.ledger.sync()
	return nil
}

func (w *writer) reread(t *task, n int64) error {
	began := time.Now()
	err := drive.ReadBack(w.path(t, true), t.back, n, t.disk)
	w.m.spent.check.Add(int64(time.Since(began)))
	w.m.checked.Add(n)
	return err
}

// settle 은 검사값을 견주고, 맞으면 제 이름을 붙여 기록한다.
func (w *writer) settle(t *task) error {
	streamed, stored := t.sum.Sum(nil), t.disk.Sum(nil)
	var phone []byte
	select {
	case phone = <-t.phone:
	case <-w.ctx.Done(): // 멈추는 중이면 아이폰의 답을 기다리지 않는다
		select {
		case phone = <-t.phone:
		default:
		}
	}
	check := "phone"
	if phone == nil {
		check, phone = "stream", streamed
	} else if !bytes.Equal(phone, stored) && t.first != nil && bytes.Equal(t.first, stored) {
		w.m.opt.Log("두 번 받은 내용이 같아 옳다고 봅니다: %s", t.file.Path) // 따로 두 번 받았는데 똑같으면 전송 오류가 아니다
		check, phone = "twice", stored
	}
	if !bytes.Equal(stored, streamed) || !bytes.Equal(stored, phone) {
		if bytes.Equal(stored, streamed) {
			t.first = stored
		}
		w.m.opt.Log("검사값이 다름: %s 받음 %x 디스크 %x 아이폰 %x", t.file.Path, streamed, stored, phone)
		os.Remove(w.path(t, true))
		t.bad = "mismatch"
		w.again = append(w.again, t)
		return nil
	}
	part, rel := w.path(t, true), t.rel
	if t.twin != "" { // 같은 이름의 파일이 이미 있다. 내용까지 같으면 받은 것을 버리고 있던 것을 쓴다
		h := sha1.New()
		if old := filepath.Join(w.m.opt.Root, filepath.FromSlash(t.twin)); drive.ReadBack(old, 0, t.file.Size, h) == nil && bytes.Equal(h.Sum(nil), stored) {
			os.Remove(part)
			return w.done(t, stored, check)
		}
	}
	for n := 2; ; n++ {
		err := drive.RenameNew(part, w.path(t, false))
		if err == nil {
			break
		}
		if _, there := os.Stat(w.path(t, false)); there != nil || n > 99 {
			return disk(err)
		}
		t.rel = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(rel, path.Ext(rel)), n, path.Ext(rel)) // 그사이 같은 이름이 생겼다
	}
	final := w.path(t, false)
	when := t.item.Taken
	if when.IsZero() {
		when = t.file.MTime
	}
	if !when.IsZero() {
		if err := drive.SetTimes(final, when); err != nil {
			w.m.opt.Log("날짜를 적지 못함: %s %v", t.rel, err)
		}
	}
	return w.done(t, stored, check)
}

// done 은 옮긴 것으로 기록한다.
func (w *writer) done(t *task, sum []byte, check string) error {
	if err := w.m.ledger.add(t.file.Path, t.file.Size, sum, t.rel, check); err != nil {
		return disk(err)
	}
	m := w.m
	m.files.Add(1)
	m.result.Bytes += t.file.Size
	if check == "phone" {
		m.result.ByPhone++
	} else {
		m.result.ByStream++
	}
	m.left[t.item]--
	if m.left[t.item] == 0 {
		m.result.Items++
		if m.OnItem != nil {
			m.OnItem(t.item)
		}
	}
	return nil
}

// report 는 0.25초마다 모습을 알린다. 돌려준 함수를 부르면 마지막 모습을 알리고 멈춘다.
func (m *Mover) report() func() {
	if m.OnProgress == nil {
		return func() {}
	}
	type mark struct {
		at    time.Time
		bytes int64
	}
	began := time.Now()
	marks := []mark{{began, 0}}
	tell := func() {
		now, got := time.Now(), m.got.Load()
		marks = append(marks, mark{now, got})
		for len(marks) > 2 && now.Sub(marks[0].at) > 6*time.Second {
			marks = marks[1:]
		}
		p := Progress{Bytes: got, Total: m.total, Files: int(m.files.Load()), All: m.all, Waiting: m.waiting.Load()}
		p.Name, _ = m.name.Load().(string)
		if s := now.Sub(marks[0].at).Seconds(); s > 0.2 {
			p.Speed = max(0, float64(got-marks[0].bytes)/s)
		}
		if s := now.Sub(began).Seconds(); s > 0.2 {
			p.Average = float64(got) / s
		}
		if rate := (p.Speed + p.Average) / 2; rate > 1 {
			p.Left = time.Duration(float64(m.total-got) / rate * float64(time.Second))
		}
		m.OnProgress(p)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				tell()
			case <-stop:
				tell()
				return
			}
		}
	}()
	return func() { close(stop); <-done }
}

// Stopped 는 사용자가 멈춘 것인지 본다.
func Stopped(err error) bool { return errors.Is(err, context.Canceled) }
