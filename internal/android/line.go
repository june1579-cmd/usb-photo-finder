// Package android 는 케이블로 연결된 갤럭시와 다른 안드로이드 휴대폰의 사진을 읽고, 옮긴 것을 지운다.
//
// 휴대폰에 앱을 깔지 않는다. Windows 탐색기가 쓰는 것과 같은 길(MTP)을 쓰므로, 휴대폰에서 '허용'만 누르면 된다.
package android

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"movebox/internal/phone"
	"movebox/internal/wpd"
)

// line 은 휴대폰과 이야기하는 한 줄이다. 휴대폰은 한 번에 한 가지 일만 할 수 있어, 모든 일을 이 줄에 세워 차례로 시킨다.
//
// 케이블이 빠졌는데도 Windows 가 하던 일에서 돌아오지 않을 때가 있다. 그러면 그 일꾼을 버려두고 끊긴 것으로 친다.
type line struct {
	id   string
	jobs chan *job
	quit chan struct{}
	once sync.Once

	mu    sync.Mutex
	err   error
	now   *job // 지금 하는 일
	since time.Time
}

// job 은 줄에 선 일 하나다. 하지 못하게 되면 run 대신 lost 를 부른다.
type job struct {
	run  func(*wpd.Session)
	lost func()
	most time.Duration // 이보다 오래 답이 없으면 끊긴 것으로 친다. 0 이면 끝날 때까지 기다린다
}

const (
	piecework = 60 * time.Second        // 조각 하나를 읽는 일
	patience  = 2500 * time.Millisecond // 이만큼 답이 없으면 아직 꽂혀 있는지 본다
)

var errClosed = phone.Fail(phone.Unplugged, nil, "닫음")

// dial 은 휴대폰을 연다.
func dial(id string) (*line, error) {
	l := &line{id: id, jobs: make(chan *job, 64), quit: make(chan struct{})}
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
			l.work(s)
			return nil
		})
	}()
	select {
	case err := <-ready:
		if err != nil {
			return nil, trouble(err, "휴대폰 열기")
		}
		go l.guard()
		return l, nil
	case <-time.After(40 * time.Second):
		l.fail(errClosed)
		return nil, phone.Fail(phone.Locked, nil, "휴대폰이 답하지 않음")
	}
}

// work 는 줄에 선 일을 차례로 한다.
func (l *line) work(s *wpd.Session) {
	for l.Err() == nil {
		select {
		case j := <-l.jobs:
			l.mu.Lock()
			l.now, l.since = j, time.Now()
			l.mu.Unlock()
			j.run(s)
			l.mu.Lock()
			l.now = nil
			l.mu.Unlock()
		case <-l.quit:
			l.fail(errClosed)
		}
	}
}

// guard 는 일꾼이 답 없는 휴대폰에 붙들려 있지 않은지 지켜보고, 끊긴 뒤에는 줄에 선 일들에게 끊겼다고 알린다.
func (l *line) guard() {
	for l.Err() == nil {
		time.Sleep(400 * time.Millisecond)
		l.mu.Lock()
		j, busy := l.now, time.Since(l.since)
		l.mu.Unlock()
		if j == nil || busy < patience {
			continue
		}
		if j.most > 0 && busy > j.most {
			l.fail(phone.Fail(phone.Unplugged, nil, "%.0f초 동안 답이 없음", busy.Seconds()))
		} else if !l.present() {
			l.fail(phone.Fail(phone.Unplugged, nil, "케이블이 빠졌는데 %.1f초 동안 돌아오지 않음", busy.Seconds()))
		}
	}
	l.mu.Lock()
	j := l.now
	l.mu.Unlock()
	if j != nil {
		time.Sleep(500 * time.Millisecond) // 끊긴 것을 스스로 알아차렸으면 곧 돌아온다
		j.lost()
	}
	for j := range l.jobs {
		j.lost()
	}
}

// present 는 휴대폰이 아직 꽂혀 있는지 Windows 에 묻는다. 묻는 일에도 답이 없으면 빠진 것으로 본다.
func (l *line) present() bool {
	yes := make(chan bool, 1)
	go func() { yes <- slices.Contains(wpd.Present(), l.id) }()
	select {
	case in := <-yes:
		return in
	case <-time.After(5 * time.Second):
		return false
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

// call 은 일을 시키고 끝날 때까지 기다린다.
func (l *line) call(what string, most time.Duration, f func(*wpd.Session) error) error {
	out := make(chan error, 2)
	l.jobs <- &job{most: most, run: func(s *wpd.Session) { out <- l.check(s, f(s), what) }, lost: func() { out <- l.gone() }}
	return <-out
}

func (l *line) gone() error {
	if err := l.Err(); phone.CodeOf(err) != "" {
		return err
	}
	return errClosed
}

// check 는 Windows 의 오류를 이 프로그램의 말로 바꾼다. 휴대폰이 답한 오류가 아니면 아직 이야기할 수 있는지 물어보고, 끊긴 것이면 줄도 끊는다.
// 케이블이 빠졌을 때 Windows 가 돌려주는 오류 번호는 그때그때 달라 번호만으로는 알 수 없다.
func (l *line) check(s *wpd.Session, err error, what string) error {
	raw := err
	if err = trouble(err, what); err == nil {
		return nil
	}
	if phone.CodeOf(err) == "" && raw != phone.ErrMissing && !wpd.Answered(raw) && !s.Alive() {
		err = phone.Fail(phone.Unplugged, raw, "%s", what)
	}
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
