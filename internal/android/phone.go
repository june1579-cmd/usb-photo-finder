package android

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"movebox/internal/library"
	"movebox/internal/phone"
	"movebox/internal/preview"
	"movebox/internal/wpd"
)

// Phone 은 '허용'까지 마친 안드로이드 휴대폰이다. 여러 고루틴에서 함께 써도 된다.
type Phone struct {
	Device wpd.Device
	Kind   phone.Kind
	Name   string // 휴대폰에 지어 둔 이름
	Model  string // SM-S921N 같은 모델 번호
	Serial string
	line   *line
	stores []store
	mu     sync.Mutex
	files  map[string]entry // 휴대폰 안의 자리 → 지금 붙어 있는 번호. 다시 꽂으면 번호가 바뀌므로 자리로 찾는다
}

type store struct {
	wpd.Storage
	at string // 기록에 남길 이름: internal, card
}

type entry struct {
	id, folder string
	size       int64
}

// KindOf 는 갤럭시인지 다른 안드로이드인지 가린다.
func KindOf(d wpd.Device) phone.Kind {
	if strings.Contains(strings.ToLower(d.ID), "vid_04e8") || strings.EqualFold(d.Maker, "samsung") {
		return phone.Galaxy
	}
	return phone.Android
}

// Open 은 휴대폰을 연다. 휴대폰에서 아직 '허용'을 누르지 않았으면 NotPaired 다.
func Open(d wpd.Device) (*Phone, error) {
	l, err := dial(d.ID)
	if err != nil {
		return nil, err
	}
	p := &Phone{Device: d, Kind: KindOf(d), line: l, files: map[string]entry{}}
	err = l.call("휴대폰 살피기", 40*time.Second, func(s *wpd.Session) error {
		about, err := s.Details()
		if err != nil {
			return err
		}
		p.Name, p.Model, p.Serial = strings.TrimSpace(about.Name), strings.TrimSpace(about.Model), strings.TrimSpace(about.Serial)
		list, err := s.Storages()
		if err != nil {
			return err
		}
		count := map[string]int{}
		for _, st := range list {
			at := "internal"
			if st.Removable {
				at = "card"
			}
			if count[at]++; count[at] > 1 {
				at = fmt.Sprintf("%s%d", at, count[at])
			}
			p.stores = append(p.stores, store{st, at})
		}
		return nil
	})
	if err == nil && len(p.stores) == 0 { // 화면이 잠겨 있거나 '허용'을 기다리는 중이면 저장 공간을 보여 주지 않는다
		err = phone.Fail(phone.NotPaired, nil, "저장 공간이 보이지 않음")
	}
	if err != nil {
		l.close()
		return nil, err
	}
	if p.Name == "" {
		p.Name = d.Name
	}
	if p.Name == "" {
		p.Name = p.Model
	}
	if p.Serial == "" {
		p.Serial = p.Model + "/" + d.ID
	}
	return p, nil
}

// Key 는 기록에 남길 고유 번호다.
func (p *Phone) Key() string { return "android:" + p.Serial }

// Err 는 연결이 끊긴 까닭이다.
func (p *Phone) Err() error { return p.line.Err() }

// Close 는 휴대폰을 놓아준다. 하던 일은 마저 하고 놓는다.
func (p *Phone) Close() { p.line.close() }

// Space 는 모든 저장 공간을 더한 크기와 남은 자리다.
func (p *Phone) Space() (total, free int64, err error) {
	err = p.line.call("저장 공간", 40*time.Second, func(s *wpd.Session) error {
		for _, st := range p.stores {
			t, f, err := s.Space(st.ID)
			if err == nil && t > 0 && f >= 0 && f <= t {
				total, free = total+t, free+f
				continue
			}
			list, err := s.Storages() // 바로 묻지 못하면 Windows 가 아는 값으로
			total, free = 0, 0
			for _, st := range list {
				total, free = total+st.Total, free+st.Free
			}
			return err
		}
		return nil
	})
	return total, free, err
}

func (p *Phone) find(path string) (entry, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	e, ok := p.files[path]
	return e, ok
}

// Traits 는 안드로이드의 솜씨다. 한 번에 한 파일만, 차례로 읽을 수 있고 검사값은 계산해 주지 않는다.
func (p *Phone) Traits() phone.Traits { return phone.Traits{Lanes: 1, Ahead: 1, Queue: true} }

// ---------------------------------------------------------------- 파일 읽기

// port 는 옮기는 쪽이 쓰는 파일 창구다.
type port struct {
	p      *Phone
	mu     sync.Mutex
	closed bool
	next   uint64
	open   map[uint64]*reading // 줄에서만 만진다
}

type reading struct {
	st         *wpd.Stream
	size, done int64
}

// Port 는 파일 창구를 연다.
func (p *Phone) Port(time.Duration) (phone.Port, error) {
	if err := p.line.Err(); err != nil {
		return nil, err
	}
	return &port{p: p, open: map[uint64]*reading{}}, nil
}

func (q *port) shut() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.closed
}

func (q *port) send(into []byte, what string, f func(*wpd.Session) ([]byte, uint64, error)) (*phone.Call, error) {
	c, l := phone.NewCall(into), q.p.line
	lost := func() { c.Finish(nil, 0, l.gone()) }
	l.jobs <- &job{most: piecework, lost: lost, run: func(s *wpd.Session) {
		if q.shut() {
			lost()
			return
		}
		data, handle, err := f(s)
		c.Finish(data, handle, l.check(s, err, what))
	}}
	return c, nil
}

func (q *port) OpenCall(path string) (*phone.Call, error) {
	return q.send(nil, "파일 열기", func(s *wpd.Session) ([]byte, uint64, error) {
		e, ok := q.p.find(path)
		if !ok {
			return nil, 0, phone.ErrMissing
		}
		r := &reading{size: e.size}
		if e.size > 0 {
			var err error
			if r.st, err = s.Stream(e.id); err != nil {
				return nil, 0, err
			}
		}
		q.next++
		q.open[q.next] = r
		return nil, q.next, nil
	})
}

func (q *port) ReadCall(handle uint64, into []byte) (*phone.Call, error) {
	return q.send(into, "파일 읽기", func(*wpd.Session) ([]byte, uint64, error) {
		r := q.open[handle]
		if r == nil || r.st == nil {
			return nil, 0, phone.ErrMissing
		}
		n := 0
		for n < len(into) {
			k, err := r.st.Read(into[n:])
			n += k
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, 0, err
			}
		}
		if r.done += int64(n); r.done == r.size { // 그사이 커진 파일(아직 찍고 있는 동영상)을 알아챈다
			var more [1]byte
			if k, _ := r.st.Read(more[:]); k > 0 {
				return nil, 0, nil
			}
		}
		return into[:n], 0, nil
	})
}

func (q *port) ReadAtCall(uint64, int64, []byte) (*phone.Call, error) { return nil, phone.ErrUnable }

func (q *port) CloseCall(handle uint64) {
	q.p.line.jobs <- &job{most: piecework, lost: func() {}, run: func(*wpd.Session) { q.drop(handle) }}
}

func (q *port) drop(handle uint64) {
	if r := q.open[handle]; r != nil && r.st != nil {
		r.st.Close()
	}
	delete(q.open, handle)
}

func (q *port) Hash(string) ([]byte, error) { return nil, phone.ErrUnable }

func (q *port) Err() error {
	if q.shut() {
		return errClosed
	}
	return q.p.line.Err()
}

// Close 는 창구를 닫는다. 줄에 서 있는 일은 하지 않고 흘려보낸다.
func (q *port) Close() {
	q.mu.Lock()
	was := q.closed
	q.closed = true
	q.mu.Unlock()
	if !was {
		q.p.line.jobs <- &job{most: piecework, lost: func() {}, run: func(*wpd.Session) {
			for h := range q.open {
				q.drop(h)
			}
		}}
	}
}

// ---------------------------------------------------------------- 작은 사진

// at 은 파일의 아무 자리나 읽는다.
type at struct {
	p  *Phone
	id string
}

func (a at) ReadAt(b []byte, off int64) (n int, err error) {
	err = a.p.line.call("조각 읽기", piecework, func(s *wpd.Session) (err error) { n, err = s.Partial(a.id, off, b); return })
	if err == nil && n < len(b) {
		err = io.EOF
	}
	return n, err
}

// Picture 는 화면에 보일 작은 사진이다.
func (p *Phone) Picture(it *library.Item) ([]byte, string, error) {
	f := it.Files[0]
	e, ok := p.find(f.Path)
	if !ok {
		return nil, "", phone.ErrMissing
	}
	b, kind, err := preview.Small(f.Path, at{p, e.id}, e.size, false)
	if err == nil || phone.CodeOf(err) != "" {
		return b, kind, err
	}
	err2 := p.line.call("작은 사진", piecework, func(s *wpd.Session) (err error) { b, err = s.Thumb(e.id); return }) // 휴대폰이 만들어 주는 것
	if err2 != nil || len(b) < 100 {
		return nil, "", err
	}
	return b, "image/jpeg", nil
}
