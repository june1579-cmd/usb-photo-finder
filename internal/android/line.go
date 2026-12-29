// Package android 는 케이블로 연결된 갤럭시와 다른 안드로이드 휴대폰의 사진을 읽고, 옮긴 것을 지운다.
//
// 휴대폰에 앱을 깔지 않는다. Windows 탐색기가 쓰는 것과 같은 길(MTP)을 쓰므로, 휴대폰에서 '허용'만 누르면 된다.
package android

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"movebox/internal/phone"
	"movebox/internal/wpd"
)

// line 은 휴대폰과 이야기하는 한 줄이다. 휴대폰은 한 번에 한 가지 일만 할 수 있어, 모든 일을 이 줄에 세워 차례로 시킨다.
type line struct {
	jobs chan func(*wpd.Session)
	quit chan struct{}
	once sync.Once
	mu   sync.Mutex
	err  error
}

var errClosed = phone.Fail(phone.Unplugged, nil, "닫음")

// dial 은 휴대폰을 연다.
func dial(id string) (*line, error) {
	l := &line{jobs: make(chan func(*wpd.Session), 64), quit: make(chan struct{})}
	ready := make(chan error, 1)
	go func() {
		_ = wpd.Do(func() error {
			s, err := wpd.Open(id)
			ready <- err
			if err != nil {
				l.fail(trouble(err, "휴대폰 열기"))
				return err
			}
			defer s.Close()
			for l.Err() == nil {
				select {
				case f := <-l.jobs:
					f(s)
				case <-l.quit:
					return nil
				}
			}
			return nil
		})
		l.fail(errClosed)
		for f := range l.jobs { // 끊긴 뒤에 온 일은 끊겼다고 알린다
			f(nil)
		}
	}()
	select {
	case err := <-ready:
		if err != nil {
			return nil, trouble(err, "휴대폰 열기")
		}
		return l, nil
	case <-time.After(40 * time.Second):
		l.fail(errClosed)
		return nil, phone.Fail(phone.Locked, nil, "휴대폰이 답하지 않음")
	}
}

func (l *line) fail(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err == nil {
		l.err = err
	}
}

// Err 는 줄이 끊긴 까닭이다. 살아 있으면 nil.
func (l *line) Err() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

func (l *line) close() { l.once.Do(func() { close(l.quit) }) }

// do 는 일을 줄에 세운다. 줄이 끊겼으면 f 는 nil 을 받는다.
func (l *line) do(f func(*wpd.Session)) { l.jobs <- f }

// call 은 일을 시키고 끝날 때까지 기다린다.
func (l *line) call(what string, f func(*wpd.Session) error) error {
	out := make(chan error, 1)
	l.do(func(s *wpd.Session) {
		if s == nil {
			out <- l.gone()
			return
		}
		out <- l.check(f(s), what)
	})
	return <-out
}

func (l *line) gone() error {
	if err := l.Err(); phone.CodeOf(err) != "" {
		return err
	}
	return errClosed
}

// check 는 Windows 의 오류를 이 프로그램의 말로 바꾸고, 끊긴 것이면 줄도 끊는다.
func (l *line) check(err error, what string) error {
	err = trouble(err, what)
	if phone.CodeOf(err) == phone.Unplugged {
		l.fail(err)
	}
	return err
}

func trouble(err error, what string) error {
	switch {
	case err == nil:
		return nil
	case phone.CodeOf(err) != "" || errors.Is(err, phone.ErrMissing):
		return err
	case wpd.Gone(err):
		return phone.Fail(phone.Unplugged, err, "%s", what)
	case err == wpd.NotFound, err == wpd.FileNotFound, err == wpd.NoObject:
		return fmt.Errorf("%s: %w (%v)", what, phone.ErrMissing, err)
	}
	return fmt.Errorf("%s: %w", what, err)
}
