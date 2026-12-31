// Package cloud 는 고른 드라이브를 아이폰 앱의 서버로 연다.
//
// 앱은 PC 와도 웹하드와도 같은 말(S3 방식)로 이야기한다. 웹하드에 없는 기능(작은 사진 만들기, 공유 화면, 아이폰 전체 백업)은 /x/ 아래에 더했다.
// 사진은 케이블로 옮길 때와 같은 폴더에 같은 이름으로 들어간다. 무브박스가 없어도 그냥 열어 볼 수 있는 보통 파일이다.
package cloud

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"movebox/internal/shelf"
)

// Host 는 서버가 프로그램에 물어보는 것들이다.
type Host interface {
	Name() string                // PC 이름
	Lang() string                // ko, en
	Version() string             // 무브박스 판
	Space() (total, free int64)  // 고른 드라이브. 연결되어 있지 않으면 0, 0
	Backup(ask BackupAsk) Backup // 아이폰 전체 백업을 시작하거나 멈추고, 지금 모습을 돌려준다
	Paired(name string)          // 새 아이폰이 연결됨
	Behind()                     // QR 을 찍은 앱이 옛 판이라 연결할 수 없다
	Signed(phone string) *Signed // 이 PC 가 그 아이폰의 앱을 언제까지 열리게 해 두었는지. 모르면 nil
	Stay()                       // 앱이 쓰는 중이니 PC 가 절전에 들어가지 않게 한다
	Log(format string, args ...any)
}

// BackupAsk 는 앱이 전체 백업에 대해 청하는 것이다.
type BackupAsk struct {
	Do      string `json:"do"`      // start, stop, 빈 글이면 물어보기만
	Address string `json:"address"` // 앱이 연결해 온 자리. 같은 Wi-Fi 이면 이 자리로 아이폰을 부른다
}

// Backup 은 전체 백업의 지금 모습이다.
type Backup struct {
	State   string  `json:"state"` // none, waiting(암호를 기다림), running, done, failed
	Done    float64 `json:"done"`  // 0~1
	Bytes   int64   `json:"bytes"`
	Files   int     `json:"files"`
	Last    int64   `json:"last"` // 마지막으로 끝난 때(초). 없으면 0
	Size    int64   `json:"size"` // 그때의 크기
	Problem string  `json:"problem"`
	Phone   string  `json:"phone"`
}

// Signed 는 아이폰에 든 무브박스 앱의 사용 허가다. PC 가 허가만 새로 넣으면 앱은 그것을 스스로 알 수 없어서, PC 가 알려 준다.
type Signed struct {
	App   string `json:"app"`   // 앱의 번호. 앱은 자기 번호와 같을 때만 믿는다
	Until int64  `json:"until"` // 열리는 기한(초)
	Auto  bool   `json:"auto"`  // 때가 되면 이 PC 가 알아서 연장한다
}

// Server 는 아이폰 앱이 말을 거는 곳이다.
type Server struct {
	host  Host
	log   func(string, ...any)
	home  string // 열쇠와 인증서를 두는 곳. 드라이브가 아니라 이 PC 의 사용자 폴더다
	keys  *keyring
	cert  tls.Certificate
	print string // 인증서의 지문
	extra *http.ServeMux

	mu      sync.RWMutex
	places  Places
	uploads map[string]*upload
	outside string // 밖에서 여는 주소
	doors   []*http.Server
	port    int
	wake    chan struct{} // 사진 색인을 깨운다
	recent  map[string]time.Time
	shares  *shares
	index   *index
	outbox  *outbox
	quit    chan struct{}
	once    sync.Once
	stayed  atomic.Int64 // 마지막으로 절전을 미룬 때(초)
	held    atomic.Bool  // PC 가 케이블로 옮기는 중이다. 앱은 사진을 올리지 않고 기다린다
	live    atomic.Int32 // 앱이 지금 주고받는 파일의 수

	shelf    *shelf.Shelf    // 드라이브 전체의 목록
	pictures *shelf.Pictures // 그 작은 사진들
}

// New 는 서버를 준비한다. 아직 네트워크에 열지 않는다.
func New(home string, host Host) (*Server, error) {
	s := &Server{host: host, log: host.Log, home: home, uploads: map[string]*upload{}, wake: make(chan struct{}, 1), recent: map[string]time.Time{}, quit: make(chan struct{})}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	var err error
	if s.cert, s.print, err = certificate(home); err != nil {
		return nil, err
	}
	if s.keys, err = openKeys(home); err != nil {
		return nil, err
	}
	s.shares = openShares(home)
	s.outbox = openOutbox(home)
	s.index = newIndex(s)
	s.extra = s.extras()
	return s, nil
}

// Use 는 드라이브의 폴더들을 정한다. 드라이브가 빠지면 빈 값을 넣는다.
func (s *Server) Use(p Places) {
	s.mu.Lock()
	same := s.places == p
	s.places = p
	s.mu.Unlock()
	if !same {
		s.index.reset()
		if p.Inner != "" {
			go func() {
				s.mark()
				s.sweep(time.Now())
			}()
		}
		s.nudge()
	}
}

// mark 는 드라이브마다 번호를 적어 둔다. 앱은 번호가 달라지면 다른 드라이브인 줄 알고, 옛 드라이브에 있던 사진을 보관했다고 믿지 않는다.
func (s *Server) mark() {
	name := in(s.where().Inner, "store.json")
	if _, err := os.Stat(name); errors.Is(err, os.ErrNotExist) && !s.away() {
		_ = s.putInner(Inner+"store.json", []byte(`{"id":"`+random(8)+`"}`))
	}
}

func (s *Server) where() Places {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.places
}

// away 는 고른 드라이브가 지금 연결되어 있지 않은지 본다.
func (s *Server) away() bool {
	total, _ := s.host.Space()
	return total == 0
}

func (s *Server) free() (int64, bool) {
	total, free := s.host.Space()
	return free, total > 0
}

// touched 는 앱이 방금 바꾼 자리를 적어 둔다. 사진 색인이 앱의 기록보다 먼저 끼어들지 않게 한다.
func (s *Server) touched(key string) {
	if x, _ := s.shelved(); x != nil {
		x.Touch()
	}
	if strings.HasPrefix(key, Photos) {
		s.mu.Lock()
		s.recent[stemOf(key)] = time.Now()
		s.mu.Unlock()
		s.nudge()
	}
}

func (s *Server) nudge() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Nudge 는 케이블로 옮긴 사진이 생겼으니 색인을 새로 하라고 알린다.
func (s *Server) Nudge() { s.nudge() }

// Counted 는 앱에서 볼 수 있는 사진의 수와, 아직 목록에 올리지 못한 수다.
func (s *Server) Counted() (ready, waiting int) { return s.index.progress() }

const firstPort = 28460

// Open 은 네트워크에 연다. want 는 지난번에 쓴 자리다.
func (s *Server) Open(want int) (port int, err error) {
	if want == 0 {
		want = firstPort
	}
	var l net.Listener
	for _, p := range []int{want, firstPort, firstPort + 1, firstPort + 2, 0} {
		if l, err = net.Listen("tcp", ":"+strconv.Itoa(p)); err == nil {
			break
		}
	}
	if err != nil {
		return 0, err
	}
	port = l.Addr().(*net.TCPAddr).Port
	s.mu.Lock()
	s.port = port
	s.mu.Unlock()
	s.Serve(s.sealed(indoors{l}))
	s.once.Do(func() { go s.index.run() })
	return port, nil
}

// sealed 는 이 PC 의 인증서로 암호화한 말만 받는다.
func (s *Server) sealed(l net.Listener) net.Listener {
	return tls.NewListener(l, &tls.Config{Certificates: []tls.Certificate{s.cert}, NextProtos: []string{"h2", "http/1.1"}})
}

// Cable 은 케이블로 온 연결도 받는다. 말하는 법과 열쇠는 같은 Wi-Fi 로 올 때와 똑같다.
func (s *Server) Cable(l net.Listener) { s.Serve(s.sealed(l)) }

// indoors 는 같은 공유기 안에서 온 연결만 받는다. 공유기 없이 인터넷에 바로 이어진 PC 도 있고 방화벽이 넓게 열려 있을 수도 있어서, 여기서 한 번 더 거른다.
// 밖에서 쓰는 길(outside)은 이 창구로 오지 않는다.
type indoors struct{ net.Listener }

func (l indoors) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil || nearby(c.RemoteAddr().String()) {
			return c, err
		}
		_ = c.Close()
	}
}

// Serve 는 이미 열어 둔 창구 하나로 받는다. 밖에서 여는 길도 이것을 쓴다.
func (s *Server) Serve(l net.Listener) {
	h := &http.Server{Handler: s, ReadHeaderTimeout: 20 * time.Second, IdleTimeout: 3 * time.Minute, ErrorLog: log.New(io.Discard, "", 0)}
	s.mu.Lock()
	s.doors = append(s.doors, h)
	s.mu.Unlock()
	go func() {
		if err := h.Serve(l); err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, http.ErrServerClosed) {
			s.log("앱 서버가 멈춤: %v", err)
		}
	}()
}

// Close 는 서버를 닫는다.
func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.quit:
	default:
		close(s.quit)
	}
	for _, h := range s.doors {
		_ = h.Close() // 이어져 있던 연결까지 모두 끊는다
	}
	s.doors = nil
	_ = s.keys.save()
}

// Outside 는 밖에서 여는 주소를 정한다. 빈 글이면 쓰지 않는다.
func (s *Server) Outside(url string) {
	s.mu.Lock()
	s.outside = url
	s.mu.Unlock()
}

// stay 는 아이폰이 보내는 사이에 PC 가 잠들지 않게 한다.
func (s *Server) stay() {
	if now, last := time.Now().Unix(), s.stayed.Load(); now-last >= 20 && s.stayed.CompareAndSwap(last, now) {
		s.host.Stay()
	}
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if e := recover(); e != nil && e != http.ErrAbortHandler {
			s.log("앱 서버 오류 %s %s: %v", r.Method, r.URL.Path, e)
			http.Error(w, "", http.StatusInternalServerError)
		}
	}()
	switch { // 무슨 프로그램인지는 답에 적지 않는다. 밖에서 여는 주소는 누구나 두드려 볼 수 있다
	case r.URL.Path == "/hello": // 같은 Wi-Fi 에서 앱이 이 PC 를 다시 찾을 때 쓴다. 열쇠가 없어도 되고, 알려 주는 것은 번호뿐이다
		_, _ = io.WriteString(w, s.keys.server())
		return
	case strings.HasPrefix(r.URL.Path, "/s/"):
		s.share(w, r)
		return
	}
	id, err := verify(r, time.Now(), s.keys.secret)
	if err != nil {
		s.keys.wrong(r, s.host)
		s.refuse(w, r, err)
		return
	}
	switch known, offer := s.keys.standing(id); {
	case !known:
		s.refuse(w, r, errNoKey)
		return
	case offer:
		s.pair(w, r, id)
		return
	}
	s.keys.seen(id, r, s.host)
	s.stay()
	defer s.stay() // 큰 파일은 받는 데만 한참 걸린다
	if strings.HasPrefix(r.URL.Path, "/x/") {
		s.extra.ServeHTTP(w, r)
		return
	}
	s.s3(w, r)
}

// pair 는 QR 을 찍은 아이폰을 맞는다. QR 의 표로는 제 열쇠를 받아 가는 것 말고는 아무것도 할 수 없다.
func (s *Server) pair(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost || r.URL.Path != "/x/pair" { // 옛 앱은 표를 열쇠로 쓰려 한다
		s.log("앱 서버: QR 을 찍은 앱이 옛 판이라 연결하지 않음")
		s.host.Behind()
		s.refuse(w, r, errNoKey)
		return
	}
	key, err := s.keys.pair(id, r.Header.Get("X-Movebox-Device"))
	if err != nil {
		s.log("앱 서버: 다른 아이폰이 이미 쓴 QR 로 연결하려 한 것을 막음 · %s", r.RemoteAddr)
		s.refuse(w, r, err)
		return
	}
	reply(w, map[string]string{"k": key.ID, "s": key.Secret})
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

// Fingerprint 는 QR 에 넣는 인증서의 지문이다. 앱은 이 지문이 아니면 연결하지 않는다.
func (s *Server) Fingerprint() string { return s.print }

func writeWhole(name string, data []byte) error {
	temp := name + ".new"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, name)
}

func itoa(n int) string { return strconv.Itoa(n) }

func in(dir, name string) string { return filepath.Join(dir, name) }
