package fakegalaxy

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"time"

	"movebox/internal/wpd"
)

// Session 은 Windows 없이 화면과 옮기기를 시험할 때, Windows 의 휴대폰 연결 기능 노릇을 한다.
type Session struct {
	*Galaxy
	ID, Maker, Name, Model, Serial string
	Opened                         atomic.Int32 // 지금 열려 있는 파일 수. 둘이 되면 진짜 휴대폰에서는 막힌다
	Overlap                        atomic.Bool
	Stuck                          atomic.Pointer[chan struct{}] // 있으면 읽기가 이것이 닫힐 때까지 돌아오지 않는다
}

// NewSession 은 갤럭시 하나를 꽂는다.
func NewSession(g *Galaxy) *Session {
	return &Session{Galaxy: g, ID: `\\?\usb#vid_04e8&pid_6860&fake`, Maker: "samsung", Name: "바다의 S24", Model: "SM-S921N", Serial: "R3CX90FAKE"}
}

// Plug 는 케이블을 꽂거나 뺀다. 다시 꽂으면 안드로이드처럼 파일 번호가 바뀐다.
func (s *Session) Plug(in bool) {
	s.mu.Lock()
	was := s.Plugged
	s.Plugged = in
	s.mu.Unlock()
	if in && !was {
		_ = s.Scan()
	}
}

// Allow 는 휴대폰의 '허용'을 누른다.
func (s *Session) Allow(yes bool) { s.mu.Lock(); s.Allowed = yes; s.mu.Unlock() }

// Refuse 는 지우기를 거절하게 한다.
func (s *Session) Refuse(yes bool) {
	s.mu.Lock()
	s.Fail = map[bool]string{true: "delete"}[yes]
	s.mu.Unlock()
}

func (s *Session) in() error {
	if !s.Plugged {
		return wpd.NotConnected
	}
	return nil
}

func (s *Session) Device() (wpd.Device, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return wpd.Device{ID: s.ID, Name: s.Name, Maker: s.Maker}, s.Plugged
}

func (s *Session) Details() (wpd.Details, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return wpd.Details{Name: s.Name, Model: s.Model, Maker: s.Maker, Version: "1.0", Serial: s.Serial, Protocol: "MTP: 1.00"}, s.in()
}

func (s *Session) Storages() (out []wpd.Storage, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Allowed {
		for i, n := range s.stores {
			out = append(out, wpd.Storage{ID: fmt.Sprintf("s%X", storeID(i)), Name: n, Removable: i > 0, Total: 256e9, Free: 31e9})
		}
	}
	return out, s.in()
}

// Space 는 저장 공간 하나의 크기와 남은 자리다. 휴대폰에 바로 묻는 것이다.
func (s *Session) Space(id string) (total, free int64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.stores {
		if id == fmt.Sprintf("s%X", storeID(i)) {
			return 256e9, 31e9 + s.freed[storeID(i)], s.in()
		}
	}
	return 0, 0, wpd.NotFound
}

func (o *Object) view() wpd.Object {
	return wpd.Object{ID: fmt.Sprintf("o%X", o.Handle), Name: o.Name, Size: o.Size, Dir: o.Dir, CanDelete: true,
		Created: time.Date(o.Mod.Year(), o.Mod.Month(), o.Mod.Day(), o.Mod.Hour(), o.Mod.Minute(), o.Mod.Second(), 0, time.UTC)}
}

func (s *Session) List(parent string) (out []wpd.Object, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var h uint32
	if n, _ := fmt.Sscanf(parent[1:], "%X", &h); n != 1 {
		return nil, wpd.NotFound
	}
	for _, k := range s.kids[h] {
		out = append(out, s.objects[k].view())
	}
	return out, s.in()
}

func (s *Session) object(id string) (*Object, error) {
	var h uint32
	if n, _ := fmt.Sscanf(id, "o%X", &h); n != 1 || s.objects[h] == nil {
		return nil, wpd.NotFound
	}
	return s.objects[h], s.in()
}

func (s *Session) Look(id string) (wpd.Object, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, err := s.object(id)
	if err != nil {
		return wpd.Object{}, err
	}
	return o.view(), nil
}

type reader struct {
	s *Session
	f *os.File
}

func (r *reader) Read(b []byte) (int, error) {
	if c := r.s.Stuck.Load(); c != nil {
		<-*c
	}
	r.s.mu.Lock()
	err, rate := r.s.in(), r.s.Rate
	r.s.mu.Unlock()
	if err != nil {
		return 0, err
	}
	n, err := r.f.Read(b[:min(len(b), 256<<10)]) // 진짜처럼 청한 것보다 적게 줄 때도 있다
	if rate > 0 {
		time.Sleep(time.Duration(float64(n) / float64(rate) * float64(time.Second)))
	}
	return n, err
}

func (r *reader) Close() error { r.s.Opened.Add(-1); return r.f.Close() }

func (s *Session) Stream(id string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, err := s.object(id)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(s.file(o))
	if err != nil {
		return nil, wpd.NotFound
	}
	if s.Opened.Add(1) > 1 {
		s.Overlap.Store(true)
	}
	return &reader{s, f}, nil
}

func (s *Session) Partial(id string, off int64, p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, err := s.object(id)
	if err != nil {
		return 0, err
	}
	f, err := os.Open(s.file(o))
	if err != nil {
		return 0, wpd.NotFound
	}
	defer f.Close()
	n, err := f.ReadAt(p, off)
	if n > 0 && errors.Is(err, io.EOF) {
		err = nil
	}
	return n, err
}

func (s *Session) Thumb(id string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	o, err := s.object(id)
	if err != nil {
		return nil, err
	}
	if b := s.thumb(o); b != nil {
		return b, nil
	}
	return nil, wpd.NotFound
}

func (s *Session) Delete(ids []string) ([]error, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.in(); err != nil {
		return nil, err
	}
	out := make([]error, len(ids))
	for i, id := range ids {
		if o, err := s.object(id); err != nil {
			out[i] = err
		} else if s.Fail == "delete" || !s.remove(o.Handle) {
			out[i] = wpd.AccessDenied
		}
	}
	return out, nil
}
