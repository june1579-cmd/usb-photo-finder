package apple

import (
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 케이블로 아이폰 앱과 이야기하기.
//
// 케이블 너머로 먼저 말을 걸 수 있는 것은 PC 뿐이다. 그래서 PC 가 앱이 열어 둔 창구로 줄을 여러 개 미리 이어 두고 기다린다.
// 앱이 그 가운데 하나에 말을 시작하면, 그 줄을 Wi-Fi 로 온 연결과 똑같이 서버에 넘긴다.
// 말은 앱과 서버 사이에서 암호화되어 있고 앱은 QR 로 받은 지문이 아닌 PC 와는 이야기하지 않으므로, 다른 PC 에 꽂아도 새는 것이 없다.

// CablePorts 는 앱이 여는 창구다. 다른 앱이 쓰고 있으면 다음 것을 연다. ios/MoveBox/Cable.swift 와 같아야 한다.
var CablePorts = []int{28471, 28472, 28473}

const (
	cableMark = "cable:" // 케이블로 온 연결의 자리는 이 말과 아이폰의 번호다
	spare     = 6        // 미리 이어 두는 줄. 앱은 한꺼번에 여섯 줄까지 쓴다
)

// Wired 는 연결해 온 자리가 케이블 너머인지, 그렇다면 어느 아이폰인지 본다.
func Wired(address string) (udid string, ok bool) { return strings.CutPrefix(address, cableMark) }

type cableAddr string

func (a cableAddr) Network() string { return "cable" }
func (a cableAddr) String() string  { return cableMark + string(a) }

// Cable 은 케이블로 오는 연결을 받는 창구(net.Listener)다.
type Cable struct {
	find func() ([]Device, error)
	dial func(Device, int) (net.Conn, error)
	log  func(string, ...any)
	out  chan net.Conn
	quit chan struct{}
	once sync.Once

	mu   sync.Mutex
	gone map[string]chan struct{} // 돌보는 아이폰마다, 빠지면 닫는 표
	open map[string]int           // 아이폰마다 앱과 이어져 있는 줄의 수
}

// NewCable 은 꽂혀 있는 아이폰들을 살피기 시작한다.
func NewCable(log func(string, ...any)) *Cable {
	return CableWith(Devices, Device.connect, log)
}

// CableWith 는 아이폰을 찾고 부르는 법을 정해 만든다. 시험할 때 쓴다.
func CableWith(find func() ([]Device, error), dial func(Device, int) (net.Conn, error), log func(string, ...any)) *Cable {
	c := &Cable{find: find, dial: dial, log: log, out: make(chan net.Conn), quit: make(chan struct{}), gone: map[string]chan struct{}{}, open: map[string]int{}}
	go c.watch()
	return c
}

// Accept 는 앱이 말을 시작한 줄을 돌려준다.
func (c *Cable) Accept() (net.Conn, error) {
	select {
	case n := <-c.out:
		return n, nil
	case <-c.quit:
		return nil, net.ErrClosed
	}
}

// Close 는 이어 둔 줄을 모두 놓는다.
func (c *Cable) Close() error {
	c.once.Do(func() { close(c.quit) })
	return nil
}

// Addr 는 창구의 자리다.
func (c *Cable) Addr() net.Addr { return cableAddr("") }

// Linked 는 지금 이 아이폰의 앱과 케이블로 이어져 있는지 본다.
func (c *Cable) Linked(udid string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.open[udid] > 0
}

func (c *Cable) watch() {
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		for id, g := range c.gone {
			close(g)
			delete(c.gone, id)
		}
	}()
	for {
		if list, err := c.find(); err == nil || CodeOf(err) == NoService {
			c.tidy(list)
		}
		select {
		case <-c.quit:
			return
		case <-time.After(1200 * time.Millisecond):
		}
	}
}

// tidy 는 새로 꽂힌 아이폰을 돌보기 시작하고 빠진 것을 놓는다.
func (c *Cable) tidy(list []Device) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := map[string]bool{}
	for _, d := range list {
		now[key(d)] = true
		if c.gone[key(d)] == nil {
			g := make(chan struct{})
			c.gone[key(d)] = g
			go c.tend(d, g)
		}
	}
	for id, g := range c.gone {
		if !now[id] {
			close(g)
			delete(c.gone, id)
		}
	}
}

// key 는 뺐다가 바로 다시 꽂은 것도 다른 것으로 본다. Apple 창구가 꽂을 때마다 번호를 새로 준다.
func key(d Device) string { return strconv.Itoa(d.ID) + "|" + d.UDID }

func (c *Cable) rest(gone <-chan struct{}, d time.Duration) bool {
	select {
	case <-gone:
		return false
	case <-c.quit:
		return false
	case <-time.After(d):
		return true
	}
}

// tend 는 아이폰 한 대에 줄을 늘 몇 개 이어 둔다. 앱이 닫혀 있으면 이따금 두드려 본다.
func (c *Cable) tend(d Device, gone <-chan struct{}) {
	slots := make(chan struct{}, spare)
	port, linked := 0, false
	for {
		select {
		case <-gone:
			return
		case <-c.quit:
			return
		case slots <- struct{}{}:
		}
		conn, at := c.knock(d, port)
		if conn == nil {
			<-slots
			if linked {
				c.log("케이블: 아이폰 앱이 닫힘")
			}
			port, linked = 0, false
			if !c.rest(gone, 1500*time.Millisecond) {
				return
			}
			continue
		}
		if port = at; !linked {
			linked = true
			c.log("케이블로 아이폰 앱과 이어짐")
		}
		go c.hold(conn, d, slots, gone)
	}
}

// knock 은 앱의 창구를 두드린다. 지난번에 열렸던 창구부터 본다.
func (c *Cable) knock(d Device, first int) (net.Conn, int) {
	if first != 0 {
		if conn, err := c.dial(d, first); err == nil {
			return conn, first
		}
	}
	for _, p := range CablePorts {
		if p == first {
			continue
		}
		if conn, err := c.dial(d, p); err == nil {
			return conn, p
		}
	}
	return nil, 0
}

// hold 는 줄 하나를 쥐고 앱이 말을 시작하기를 기다렸다가 서버에 넘긴다.
func (c *Cable) hold(conn net.Conn, d Device, slots <-chan struct{}, gone <-chan struct{}) {
	l := &cabled{Conn: conn, from: cableAddr(d.UDID), done: make(chan struct{})}
	began := time.Now()
	c.count(d.UDID, 1)
	go func() { // 케이블이 빠지거나 서버를 끄면 쓰던 줄도 놓는다
		select {
		case <-gone:
		case <-c.quit:
		case <-l.done:
		}
		_ = l.Close()
		c.count(d.UDID, -1)
	}()
	head := make([]byte, 16<<10)
	n, err := conn.Read(head)
	if err != nil {
		_ = l.Close()
		if time.Since(began) < time.Second { // 잇자마자 끊는 앱을 쉼 없이 두드리지 않는다
			c.rest(gone, time.Second)
		}
		<-slots
		return
	}
	<-slots
	l.head = head[:n]
	select {
	case c.out <- l:
	case <-c.quit:
		_ = l.Close()
	}
}

func (c *Cable) count(udid string, n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.open[udid] += n; c.open[udid] <= 0 {
		delete(c.open, udid)
	}
}

// cabled 는 앱이 말을 시작한 줄이다. 먼저 읽어 둔 첫마디를 이어서 준다.
type cabled struct {
	net.Conn
	head []byte
	from cableAddr
	done chan struct{}
	once sync.Once
}

func (c *cabled) Read(b []byte) (int, error) {
	if len(c.head) > 0 {
		n := copy(b, c.head)
		c.head = c.head[n:]
		return n, nil
	}
	return c.Conn.Read(b)
}

func (c *cabled) RemoteAddr() net.Addr { return c.from }

func (c *cabled) Close() (err error) {
	c.once.Do(func() {
		close(c.done)
		err = c.Conn.Close()
	})
	return err
}
