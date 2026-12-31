// Package signer 는 아이폰 앱의 사용 허가를 Apple 에서 새로 받아 오는 도우미(signer 폴더의 Rust 프로그램)를 부른다.
//
// 로그인과 서명은 공개 라이브러리 isideload 가 한다. Apple 이 로그인 방식을 바꾸면 그 라이브러리의 새 판으로 바꾸면 된다.
// 도우미는 한 번에 한 가지 일을 하고 끝난다. 말은 표준 입출력으로 JSON 을 한 줄씩 주고받는다.
package signer

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Fail 은 도우미가 하지 못한 까닭이다.
type Fail struct {
	Kind string `json:"kind"` // login, password, locked, computer, team, certs, apps, banned, unlock, trust, phone, cable, net, stop, code, apple, other. 뜻은 signer/src/fail.rs 에 있다
	Code int64  `json:"code"`
	Text string `json:"text"`
}

func (f *Fail) Error() string { return f.Kind + ": " + f.Text }

// KindOf 는 까닭의 갈래다. 도우미가 말한 것이 아니면 other 다.
func KindOf(err error) string {
	var f *Fail
	if errors.As(err, &f) {
		return f.Kind
	}
	if err == nil {
		return ""
	}
	return "other"
}

// Account 는 로그인해 둔 계정이다.
type Account struct {
	Email string `json:"email"` // 화면에 보일 수 있게 가린 것
	Team  string `json:"team"`
	Until int64  `json:"until"` // 이 로그인이 끝나는 때(밀리초). Apple 이 말한 대로다
}

// Number 는 확인 번호를 문자로 받을 수 있는 전화번호다.
type Number struct {
	ID   int    `json:"id"`
	Text string `json:"text"` // Apple 이 가려서 준 것
}

// Question 은 확인 번호를 달라는 말이다.
type Question struct {
	SMS     bool     `json:"sms"`    // 문자로 보냈다. 아니면 다른 Apple 기기의 화면에 나온다
	Choose  bool     `json:"choose"` // 번호를 보내지 못했다. 받을 곳을 골라야 한다
	Numbers []Number `json:"numbers"`
	Wrong   string   `json:"wrong"` // 앞서 넣은 번호가 틀렸으면 Apple 이 한 말
}

// Answer 는 그 대답이다. 빈 대답이면 로그인을 그만둔다.
type Answer struct {
	Code    string `json:"code,omitempty"`
	SMS     int    `json:"sms,omitempty"`     // 이 전화번호로 문자를 보내라
	Devices bool   `json:"devices,omitempty"` // 다른 Apple 기기로 보내라
	Again   bool   `json:"again,omitempty"`   // 다시 보내라
}

// Program 은 시험할 때 대신 부를 도우미의 자리다. 내보내는 프로그램에서는 늘 비어 있다.
var Program string

// Helper 는 도우미를 부르는 창구다.
type Helper struct {
	dir string // 도우미를 풀어 둘 곳
	log func(string, ...any)
	mu  sync.Mutex
}

func New(dir string, log func(string, ...any)) *Helper { return &Helper{dir: dir, log: log} }

// Ready 는 이 판에 도우미가 들어 있는지 본다.
func (h *Helper) Ready() bool { return Program != "" || len(program) > 0 }

// path 는 부를 도우미의 자리다. 프로그램에 든 것을 풀어 두고, 부를 때마다 내용이 그대로인지 확인한다.
func (h *Helper) path() (string, error) {
	if Program != "" {
		return Program, nil
	}
	if len(program) == 0 {
		return "", &Fail{Kind: "other", Text: "이 판에는 도우미가 없음"}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	sum := sha256.Sum256(program)
	name := filepath.Join(h.dir, "signer-"+hex.EncodeToString(sum[:6])+".exe")
	if b, err := os.ReadFile(name); err == nil && sha256.Sum256(b) == sum {
		return name, nil
	}
	if err := os.MkdirAll(h.dir, 0o700); err != nil {
		return "", err
	}
	if old, _ := filepath.Glob(filepath.Join(h.dir, "signer-*.exe")); len(old) > 0 {
		for _, o := range old {
			_ = os.Remove(o)
		}
	}
	temp := name + ".new"
	if err := os.WriteFile(temp, program, 0o700); err != nil {
		return "", err
	}
	return name, os.Rename(temp, name)
}

type line struct {
	Done     json.RawMessage `json:"done"`
	Error    *Fail           `json:"error"`
	Progress *float64        `json:"progress"`
	Ask      string          `json:"ask"`
	Question
}

// run 은 도우미에게 일 하나를 시킨다. 도우미가 묻거나 얼마나 했는지 알려 오면 each 를 부른다. each 가 돌려준 것은 도우미에게 보낸다.
func (h *Helper) run(ctx context.Context, want any, out any, each func(line) any) error {
	at, err := h.path()
	if err != nil {
		return err
	}
	c := exec.CommandContext(ctx, at)
	quiet(c)
	c.WaitDelay = 5 * time.Second
	in, err := c.StdinPipe()
	if err != nil {
		return err
	}
	said, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	notes, err := c.StderrPipe()
	if err != nil {
		return err
	}
	if err = c.Start(); err != nil {
		return err
	}
	heard := make(chan struct{})
	go func() { h.note(notes); close(heard) }()
	tell := json.NewEncoder(in)
	if err = tell.Encode(want); err != nil {
		in.Close()
		_ = c.Wait()
		return err
	}
	var last line
	lines := bufio.NewScanner(said)
	lines.Buffer(nil, 4<<20)
	for lines.Scan() {
		var l line
		if json.Unmarshal(lines.Bytes(), &l) != nil {
			continue
		}
		if l.Done != nil || l.Error != nil {
			last = l
			break
		}
		if each != nil {
			if back := each(l); back != nil {
				_ = tell.Encode(back)
			}
		}
	}
	in.Close()
	_, _ = io.Copy(io.Discard, said)
	<-heard
	err = c.Wait()
	switch {
	case last.Error != nil:
		last.Error.Text = mail.ReplaceAllString(last.Error.Text, "***") // 까닭은 기록에 남는다
		return last.Error
	case ctx.Err() != nil:
		return &Fail{Kind: "stop", Text: ctx.Err().Error()}
	case last.Done == nil:
		return &Fail{Kind: "other", Text: "도우미가 말없이 끝남: " + errText(err)}
	case out != nil:
		return json.Unmarshal(last.Done, out)
	}
	return nil
}

var mail = regexp.MustCompile(`[^\s<>"'()]+@[^\s<>"'()]+`)

func errText(err error) string {
	if err == nil {
		return "0"
	}
	return err.Error()
}

// note 는 도우미가 남긴 말을 기록에 옮긴다. 계정이 드러날 수 있는 줄은 옮기지 않는다.
func (h *Helper) note(r io.Reader) {
	lines, n := bufio.NewScanner(r), 0
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		s := strings.TrimSpace(lines.Text())
		if s == "" || strings.Contains(s, "@") || n >= 60 {
			continue
		}
		if r := []rune(s); len(r) > 300 {
			s = string(r[:300]) + "…"
		}
		n++
		h.log("  도우미: %s", s)
	}
	_, _ = io.Copy(io.Discard, r)
}

// Status 는 로그인해 둔 계정이다. 없으면 빈 값이다.
func (h *Helper) Status(ctx context.Context) (a Account, err error) {
	err = h.run(ctx, map[string]any{"do": "status"}, &a, nil)
	return a, err
}

// Login 은 로그인한다. 암호는 도우미가 Apple 에 증명할 때만 쓰고 어디에도 적지 않는다. team 이 있으면 그 팀의 계정이어야 한다.
func (h *Helper) Login(ctx context.Context, email, password, team string, ask func(Question) Answer) (a Account, err error) {
	err = h.run(ctx, map[string]any{"do": "login", "email": email, "password": password, "team": team}, &a, func(l line) any {
		if l.Ask != "code" {
			return nil
		}
		return ask(l.Question)
	})
	return a, err
}

// Renew 는 이 앱의 허가를 새로 받는다.
func (h *Helper) Renew(ctx context.Context, app, name, udid, device string) ([]byte, error) {
	var out struct{ Permit []byte }
	err := h.run(ctx, map[string]any{"do": "renew", "app": app, "name": name, "udid": udid, "device": device}, &out, nil)
	return out.Permit, err
}

// Install 은 앱을 다시 서명해 케이블로 넣는다. replace 면 서명 인증서 자리가 없을 때 무브박스와 iloader 가 만든 옛것을 버린다.
func (h *Helper) Install(ctx context.Context, ipa, udid, device, team string, replace bool, progress func(float64)) error {
	return h.run(ctx, map[string]any{"do": "install", "ipa": ipa, "udid": udid, "device": device, "team": team, "replace": replace}, nil, func(l line) any {
		if l.Progress != nil && progress != nil {
			progress(*l.Progress)
		}
		return nil
	})
}

// Logout 은 로그인을 지운다.
func (h *Helper) Logout(ctx context.Context) error {
	return h.run(ctx, map[string]any{"do": "logout"}, nil, nil)
}
