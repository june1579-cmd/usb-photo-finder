//go:build !windows

package wpd

import (
	"context"
	"errors"
	"io"
)

// Fake 가 있으면 Windows 가 아닌 곳에서도 아이폰 지우기 흐름을 시험할 수 있다.
var Fake interface {
	Walk(each func(Object))
	Delete(ids []string) []error
}

// Handset 은 시험할 때 안드로이드 휴대폰 노릇을 하는 것이다.
type Handset interface {
	Device() (Device, bool) // 꽂혀 있지 않으면 거짓
	Details() (Details, error)
	Storages() ([]Storage, error)
	Space(id string) (total, free int64, err error)
	List(parent string) ([]Object, error)
	Look(id string) (Object, error)
	Stream(id string) (io.ReadCloser, error)
	Partial(id string, off int64, p []byte) (int, error)
	Thumb(id string) ([]byte, error)
	Delete(ids []string) ([]error, error)
}

// Handsets 는 지금 있는 가짜 휴대폰들이다.
var Handsets []Handset

var errOnly = errors.New("Windows 에서만")

type Session struct {
	h    Handset
	open map[*Stream]bool
}

func Do(f func() error) error { return f() }

func Present() (out []string) {
	list, _ := Devices()
	for _, d := range list {
		out = append(out, d.ID)
	}
	return out
}

func Devices() (out []Device, err error) {
	for _, h := range Handsets {
		if d, ok := h.Device(); ok {
			out = append(out, d)
		}
	}
	return out, nil
}

func Phones() ([]string, error) {
	if Fake == nil {
		return nil, nil
	}
	return []string{"fake"}, nil
}

func Open(id string) (*Session, error) {
	for _, h := range Handsets {
		if d, ok := h.Device(); ok && d.ID == id {
			return &Session{h: h, open: map[*Stream]bool{}}, nil
		}
	}
	if Fake == nil || id != "fake" {
		return nil, errOnly
	}
	return &Session{}, nil
}

func (s *Session) Close() {
	for st := range s.open {
		st.Close()
	}
}

func (s *Session) Walk(ctx context.Context, enter func(string) bool, each func(Object)) error {
	asked := map[string]bool{} // 진짜처럼 폴더마다 한 번만 묻는다
	Fake.Walk(func(o Object) {
		in, ok := asked[o.Folder]
		if !ok {
			in = enter == nil || enter(o.Folder)
			asked[o.Folder] = in
		}
		if in {
			each(o)
		}
	})
	return ctx.Err()
}

func (s *Session) Delete(ids []string) ([]error, error) {
	if s.h != nil {
		return s.h.Delete(ids)
	}
	return Fake.Delete(ids), nil
}

func (s *Session) Tag(id string) (Tag, error) {
	if f, ok := Fake.(interface{ Tag(string) (Tag, error) }); ok {
		return f.Tag(id)
	}
	return Tag{}, errOnly
}

func (s *Session) Thumb(id string) ([]byte, error) {
	if s.h == nil {
		return nil, errOnly
	}
	return s.h.Thumb(id)
}

func (s *Session) Details() (Details, error)            { return s.h.Details() }
func (s *Session) Storages() ([]Storage, error)         { return s.h.Storages() }
func (s *Session) List(parent string) ([]Object, error) { return s.h.List(parent) }
func (s *Session) Look(id string) (Object, error)       { return s.h.Look(id) }
func (s *Session) Slow() bool                           { return false }
func (s *Session) Space(id string) (total, free int64, err error) {
	return s.h.Space(id)
}
func (s *Session) Alive() bool { _, err := s.h.Details(); return err == nil }
func (s *Session) Partial(id string, off int64, p []byte) (int, error) {
	return s.h.Partial(id, off, p)
}

type Stream struct {
	s    *Session
	r    io.ReadCloser
	Best int
}

func (s *Session) Stream(id string) (*Stream, error) {
	r, err := s.h.Stream(id)
	if err != nil {
		return nil, err
	}
	st := &Stream{s: s, r: r, Best: 1 << 20}
	s.open[st] = true
	return st, nil
}

func (st *Stream) Read(b []byte) (int, error) { return st.r.Read(b) }
func (st *Stream) Close()                     { st.r.Close(); delete(st.s.open, st) }
