// Package phone 은 아이폰과 안드로이드가 함께 쓰는 모양을 정한다. 옮기는 쪽은 어느 휴대폰인지 몰라도 된다.
package phone

import (
	"errors"
	"fmt"
	"sync"
)

// Kind 는 휴대폰의 종류다. 화면의 말과 폴더 이름이 이것에 따라 달라진다.
type Kind string

const (
	IPhone  Kind = "iphone"
	Galaxy  Kind = "galaxy"
	Android Kind = "android"
)

// Code 는 화면에서 무엇을 안내할지 고르는 데 쓰는 짧은 까닭이다.
type Code string

const (
	NoService Code = "NoService" // 이 PC 에 Apple 창구가 없다
	NotPaired Code = "NotPaired" // 휴대폰에서 아직 '신뢰'나 '허용'을 누르지 않았다
	Locked    Code = "Locked"    // 휴대폰이 잠겨 있다
	Unplugged Code = "Unplugged" // 케이블이 빠졌거나 끊겼다
	Refused   Code = "Refused"   // 휴대폰이 거절했다
	Broken    Code = "Broken"    // 약속과 다른 응답
)

// Error 는 휴대폰과 이야기하다 생긴 오류다.
type Error struct {
	Code   Code
	Detail string
	Err    error
}

func (e *Error) Error() string {
	s := string(e.Code)
	if e.Detail != "" {
		s += " " + e.Detail
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

func (e *Error) Unwrap() error { return e.Err }

// CodeOf 는 오류의 까닭을 꺼낸다. 모르는 오류면 빈 글이다.
func CodeOf(err error) Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Fail 은 까닭이 있는 오류를 만든다.
func Fail(code Code, err error, format string, args ...any) error {
	return &Error{Code: code, Detail: fmt.Sprintf(format, args...), Err: err}
}

// ErrMissing 은 그 파일이 없다는 뜻이다.
var ErrMissing = errors.New("파일이 없음")

// ErrUnable 은 이 휴대폰이 할 줄 모르는 일이라는 뜻이다.
var ErrUnable = errors.New("이 휴대폰은 할 수 없음")

// IsMissing 은 그 파일이나 폴더가 없다는 뜻인지 본다.
func IsMissing(err error) bool { return errors.Is(err, ErrMissing) }

// Call 은 보내 놓고 답을 기다리는 청 하나다.
type Call struct {
	Into   []byte // 답을 받을 그릇
	once   sync.Once
	done   chan struct{}
	data   []byte
	handle uint64
	err    error
}

// NewCall 은 청을 만든다. 답이 오면 Finish 를 부른다.
func NewCall(into []byte) *Call { return &Call{Into: into, done: make(chan struct{})} }

// Finish 는 답을 적고 기다리던 쪽을 깨운다. 처음 온 답만 받는다. 끊긴 것으로 치고 포기한 뒤에 늦은 답이 올 수 있다.
func (c *Call) Finish(data []byte, handle uint64, err error) {
	c.once.Do(func() {
		c.data, c.handle, c.err = data, handle, err
		close(c.done)
	})
}

// Wait 는 답이 올 때까지 기다린다.
func (c *Call) Wait() ([]byte, error) {
	<-c.done
	return c.data, c.err
}

// Done 은 답이 오면 닫힌다.
func (c *Call) Done() <-chan struct{} { return c.done }

// Handle 은 파일 열기의 답에서 파일 번호를 꺼낸다.
func (c *Call) Handle() (uint64, error) {
	_, err := c.Wait()
	if err == nil && c.handle == 0 {
		err = Fail(Broken, nil, "파일 열기 응답")
	}
	return c.handle, err
}

// Port 는 휴대폰의 파일 창구다. 청을 보내 놓고 답은 나중에 받아, 케이블이 쉬는 틈을 없앤다.
type Port interface {
	OpenCall(path string) (*Call, error)
	ReadAtCall(handle uint64, off int64, into []byte) (*Call, error) // 자리를 대고 읽기
	ReadCall(handle uint64, into []byte) (*Call, error)              // 이어 읽기
	CloseCall(handle uint64)
	Hash(path string) ([]byte, error) // 휴대폰이 스스로 계산한 SHA-1
	Err() error
	Close()
}

// Traits 는 휴대폰 종류마다 다른 솜씨다.
type Traits struct {
	Lanes  int  // 함께 열어 겹쳐 받을 수 있는 창구 수
	Ahead  int  // 미리 열어 두는 파일 수
	ReadAt bool // 자리를 대고 읽을 줄 안다
	Queue  bool // 이어 읽기도 답을 기다리지 않고 줄 세울 수 있다
	Hash   bool // 스스로 검사값을 계산한다
}
