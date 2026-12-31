package apple_test

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"movebox/internal/apple"
	"movebox/internal/fakephone"
)

// phoneApp 은 아이폰 앱의 케이블 창구를 흉내 낸다. PC 가 이어 둔 줄을 모아 두었다가 하나씩 꺼내 말한다.
type phoneApp struct {
	l    net.Listener
	idle chan net.Conn
	mu   sync.Mutex
	all  []net.Conn
}

func openApp(t *testing.T) *phoneApp {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a := &phoneApp{l: l, idle: make(chan net.Conn, 100)}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			a.mu.Lock()
			a.all = append(a.all, c)
			a.mu.Unlock()
			a.idle <- c
		}
	}()
	t.Cleanup(a.close)
	return a
}

func (a *phoneApp) close() {
	a.l.Close()
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, c := range a.all {
		c.Close()
	}
}

func (a *phoneApp) client() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, MaxConnsPerHost: 6,
		Dial: func(string, string) (net.Conn, error) {
			select {
			case c := <-a.idle:
				return c, nil
			case <-time.After(3 * time.Second):
				return nil, io.ErrNoProgress
			}
		}}}
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("기다려도 안 됨: " + what)
}

// 앱이 꺼져 있다가 켜지고, 케이블이 빠졌다 다시 꽂히고, 서버가 닫히는 동안의 일을 차례로 본다.
func TestCable(t *testing.T) {
	fake := start(t, map[string][]byte{"DCIM/100APPLE/IMG_0001.JPG": []byte("x")})
	before := runtime.NumGoroutine()
	var got atomic.Int64
	var from sync.Map
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := apple.Wired(r.RemoteAddr)
		from.Store(id, ok)
		n, _ := io.Copy(io.Discard, r.Body)
		got.Add(n)
		_, _ = w.Write(bytes.Repeat([]byte("답"), 100000))
	}))
	s.Listener.Close()
	var said sync.Map
	cable := apple.NewCable(func(f string, a ...any) { said.Store(f, true) })
	s.Listener = cable
	s.EnableHTTP2 = true
	s.StartTLS()

	time.Sleep(300 * time.Millisecond)
	if cable.Linked(fakephone.UDID) {
		t.Fatal("앱이 없는데 이어졌다고 함")
	}
	app := openApp(t)
	fake.Set(func(p *fakephone.Phone) { p.Apps = map[int]string{apple.CablePorts[1]: app.l.Addr().String()} }) // 첫 창구는 다른 앱이 쓰고 있다
	until(t, "앱과 이어짐", func() bool { return cable.Linked(fakephone.UDID) })

	body := make([]byte, 40<<20)
	_, _ = rand.Read(body)
	cl := app.client()
	began := time.Now()
	var wg sync.WaitGroup
	for range 10 { // 이어 둔 줄보다 많이 한꺼번에
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := cl.Post("https://127.0.0.1/", "x", bytes.NewReader(body))
			if err != nil {
				t.Error(err)
				return
			}
			defer r.Body.Close()
			if b, err := io.ReadAll(r.Body); err != nil || len(b) != 300000 {
				t.Error(len(b), err)
			}
		}()
	}
	wg.Wait()
	if got.Load() != 10*int64(len(body)) {
		t.Fatal(got.Load())
	}
	t.Logf("케이블로 %dMB, 초당 %.0fMB", got.Load()>>20, float64(got.Load()>>20)/time.Since(began).Seconds())
	if ok, _ := from.Load(fakephone.UDID); ok != true {
		t.Fatal("어느 아이폰인지 모름")
	}

	fake.Unplug()
	until(t, "빠진 것을 앎", func() bool { return !cable.Linked(fakephone.UDID) })
	if _, err := cl.Get("https://127.0.0.1/"); err == nil {
		t.Fatal("케이블이 빠졌는데 대답함")
	}
	for len(app.idle) > 0 {
		<-app.idle
	}
	fake.Set(func(p *fakephone.Phone) { p.Plugged = true })
	until(t, "다시 이어짐", func() bool { return cable.Linked(fakephone.UDID) })
	cl = app.client()
	if r, err := cl.Get("https://127.0.0.1/"); err != nil {
		t.Fatal(err)
	} else {
		r.Body.Close()
	}

	app.close() // 앱이 뒤로 가서 창구를 닫음
	until(t, "앱이 닫힌 것을 앎", func() bool { return !cable.Linked(fakephone.UDID) })
	app = openApp(t)
	fake.Set(func(p *fakephone.Phone) { p.Apps = map[int]string{apple.CablePorts[0]: app.l.Addr().String()} })
	until(t, "앱이 돌아옴", func() bool { return cable.Linked(fakephone.UDID) })

	cl.CloseIdleConnections()
	s.CloseClientConnections()
	s.Close()
	until(t, "서버를 닫으면 줄도 놓음", func() bool { return !cable.Linked(fakephone.UDID) })
	app.close()
	until(t, "남은 일꾼이 없음", func() bool { return runtime.NumGoroutine() <= before+2 })
	said.Range(func(k, _ any) bool {
		if strings.Contains(k.(string), "%!") {
			t.Error(k)
		}
		return true
	})
}

// 잇자마자 끊는 앱을 쉼 없이 두드리지 않는다.
func TestCableCalm(t *testing.T) {
	var n atomic.Int64
	c := apple.CableWith(func() ([]apple.Device, error) { return []apple.Device{{ID: 1, UDID: "x"}}, nil },
		func(apple.Device, int) (net.Conn, error) {
			n.Add(1)
			a, b := net.Pipe()
			b.Close()
			return a, nil
		}, t.Logf)
	defer c.Close()
	time.Sleep(1500 * time.Millisecond)
	if n.Load() > 14 {
		t.Fatal("1.5초에", n.Load(), "번 두드림")
	}
}
