// Package outside 는 집이나 매장 밖에서도 이 PC 를 열 수 있는 안전한 https 주소를 만든다.
//
// Tailscale 을 프로그램 안에 넣어 쓴다. 따로 설치할 것도, 공유기를 만질 것도 없다. 사용자가 브라우저에서 한 번 로그인하고 '허용'을 누르면
// https://pc-….….ts.net 주소가 생기고, 그리로 온 연결은 이 PC 의 앱 서버가 받는다. 암호는 이 PC 에서 풀리므로 Tailscale 도 내용을 볼 수 없다.
package outside

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/envknob"
	"tailscale.com/ipn"
	"tailscale.com/tsnet"
)

// Step 은 지금 어디까지 왔는지다.
type Step string

const (
	Off      Step = "off"
	Starting Step = "starting"
	Login    Step = "login" // 브라우저에서 로그인하기를 기다림
	Allow    Step = "allow" // 밖에서 여는 것을 허용하기를 기다림
	Ready    Step = "ready"
	Failed   Step = "failed"
)

// State 는 화면에 보일 모습이다.
type State struct {
	Step    Step   `json:"step"`
	URL     string `json:"url"`     // 사용자가 열어 볼 주소(로그인, 허용)
	Address string `json:"address"` // 다 되면 앱이 쓸 주소
	Problem string `json:"problem"`
}

// Gate 는 밖으로 난 문 하나다.
type Gate struct {
	dir     string
	log     func(string, ...any)
	serve   func(net.Listener)
	changed func(State)

	mu     sync.Mutex
	state  State
	cancel context.CancelFunc
	done   chan struct{}
}

// New 는 문을 준비한다. dir 에는 로그인한 정보가 남는다.
func New(dir string, serve func(net.Listener), changed func(State), log func(string, ...any)) *Gate {
	return &Gate{dir: dir, serve: serve, changed: changed, log: log, state: State{Step: Off}}
}

// State 는 지금 모습이다.
func (g *Gate) State() State {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state
}

func (g *Gate) set(s State) {
	g.mu.Lock()
	same := g.state == s
	g.state = s
	g.mu.Unlock()
	if !same {
		g.log("밖에서 사용: %s %s %s", s.Step, s.Address, s.Problem)
		g.changed(s)
	}
}

// Open 은 문을 연다. 이미 열려 있으면 그대로 둔다.
func (g *Gate) Open() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	g.cancel, g.done = cancel, make(chan struct{})
	done := g.done
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			err := g.run(ctx)
			if ctx.Err() != nil {
				break
			}
			g.log("밖에서 사용이 끊김: %v", err)
			text := "network"
			if err != nil {
				text = err.Error()
			}
			g.set(State{Step: Failed, Problem: text})
			select {
			case <-ctx.Done():
			case <-time.After(30 * time.Second): // 인터넷이 끊겼다 돌아온 것일 수 있다
			}
		}
		g.set(State{Step: Off})
	}()
}

// Close 는 문을 닫는다. forget 이면 로그인한 정보도 지운다.
func (g *Gate) Close(forget bool) {
	g.mu.Lock()
	cancel, done := g.cancel, g.done
	g.cancel = nil
	g.mu.Unlock()
	if cancel != nil {
		cancel()
		select {
		case <-done:
		case <-time.After(8 * time.Second):
		}
	}
	if forget {
		_ = os.RemoveAll(g.dir)
	}
}

// called 는 밖에서 여는 주소에 들어갈 이름이다. 이 주소는 누구나 볼 수 있는 인증서 기록에 남는다. 무슨 프로그램이 열려 있는지 드러나지 않는 이름을 한 번 지어 계속 쓴다.
func called(dir string) (string, error) {
	file := filepath.Join(dir, "name")
	if b, err := os.ReadFile(file); err == nil && len(b) > 0 {
		return strings.TrimSpace(string(b)), nil
	}
	name := "movebox" // 이름을 짓지 않던 판에서 이미 로그인했으면 그대로 둔다. 바꾸면 앱이 아는 주소가 달라진다
	if list, err := os.ReadDir(dir); err != nil {
		return "", err
	} else if len(list) == 0 {
		b := make([]byte, 4)
		_, _ = rand.Read(b)
		name = "pc-" + hex.EncodeToString(b)
	}
	return name, os.WriteFile(file, []byte(name), 0o600)
}

func (g *Gate) run(ctx context.Context) error {
	envknob.SetNoLogsNoSupport() // 이 PC 의 기록을 Tailscale 에 보내지 않는다
	if err := os.MkdirAll(g.dir, 0o700); err != nil {
		return err
	}
	name, err := called(g.dir)
	if err != nil {
		return err
	}
	quiet := func(string, ...any) {}
	s := &tsnet.Server{Dir: g.dir, Hostname: name, Logf: quiet, UserLogf: quiet}
	defer s.Close()
	if s := g.State(); s.Step != Failed {
		g.set(State{Step: Starting})
	}
	if err = s.Start(); err != nil {
		return err
	}
	lc, err := s.LocalClient()
	if err != nil {
		return err
	}
	if err = g.login(ctx, lc); err != nil {
		return err
	}
	if err = g.allow(ctx, lc); err != nil {
		return err
	}
	var l net.Listener
	for try := 0; ; try++ { // 허용한 직후에는 인증서가 준비되기까지 조금 걸린다
		if l, err = s.ListenFunnel("tcp", ":443"); err == nil {
			break
		}
		if try >= 20 || !wait(ctx, 3*time.Second) {
			return err
		}
	}
	defer l.Close()
	names := s.CertDomains()
	if len(names) == 0 {
		return errors.New("주소를 받지 못함")
	}
	g.serve(l)
	g.set(State{Step: Ready, Address: "https://" + names[0]})
	for wait(ctx, 20*time.Second) { // 다른 곳에서 로그아웃하거나 기한이 지났는지 가끔 본다
		if st, err := lc.StatusWithoutPeers(ctx); err == nil && st.BackendState == ipn.NeedsLogin.String() {
			return errors.New("다시 로그인해야 함")
		}
	}
	return ctx.Err()
}

func wait(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (g *Gate) login(ctx context.Context, lc *local.Client) error {
	asked := false
	for {
		st, err := lc.StatusWithoutPeers(ctx)
		if err != nil {
			return err
		}
		switch st.BackendState {
		case ipn.Running.String():
			return nil
		case ipn.NeedsLogin.String(), ipn.NeedsMachineAuth.String():
			if st.AuthURL != "" {
				g.set(State{Step: Login, URL: st.AuthURL})
			} else if !asked {
				asked = true
				_ = lc.StartLoginInteractive(ctx)
			}
		}
		if !wait(ctx, 800*time.Millisecond) {
			return ctx.Err()
		}
	}
}

// allow 는 밖에서 여는 기능(Funnel)과 https 인증서가 켜질 때까지 기다린다. 꺼져 있으면 Tailscale 이 켜는 화면의 주소를 준다.
func (g *Gate) allow(ctx context.Context, lc *local.Client) error {
	var asked time.Time
	for {
		st, err := lc.StatusWithoutPeers(ctx)
		if err != nil {
			return err
		}
		if st.Self != nil && ipn.CheckFunnelAccess(443, st.Self) == nil && len(st.CertDomains) > 0 {
			return nil
		}
		if time.Since(asked) > 45*time.Second {
			asked = time.Now()
			q, err := lc.QueryFeature(ctx, "funnel")
			switch {
			case err != nil:
				g.log("밖에서 사용: 허용 상태를 묻지 못함: %v", err)
			case !q.Complete && q.URL != "":
				g.set(State{Step: Allow, URL: q.URL})
			}
		}
		if !wait(ctx, 1500*time.Millisecond) {
			return ctx.Err()
		}
	}
}
