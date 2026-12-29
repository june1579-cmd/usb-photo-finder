//go:build !windows

package wpd

import (
	"context"
	"errors"
)

// Fake 가 있으면 Windows 가 아닌 곳에서도 지우기 흐름을 시험할 수 있다.
var Fake interface {
	Walk(each func(Object))
	Delete(ids []string) []error
}

type Session struct{}

func Do(f func() error) error { return f() }

func Phones() ([]string, error) {
	if Fake == nil {
		return nil, nil
	}
	return []string{"fake"}, nil
}

func Open(string) (*Session, error) {
	if Fake == nil {
		return nil, errors.New("Windows 에서만")
	}
	return &Session{}, nil
}

func (s *Session) Close() {}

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

func (s *Session) Delete(ids []string) ([]error, error) { return Fake.Delete(ids), nil }

func (s *Session) Thumb(string) ([]byte, error) { return nil, errors.New("Windows 에서만") }
