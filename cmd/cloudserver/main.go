//go:build !windows

// 아이폰 앱을 시험할 때 쓰는 서버. 진짜 무브박스와 같은 서버를 폴더 하나에 열고, 앱에 넣을 연결 글을 파일에 적는다.
// 연결 글은 한 번만 쓸 수 있으므로, 쓰이면 새것을 다시 적어 둔다.
//
//	go run ./cmd/cloudserver -dir /tmp/pc -link /tmp/link.txt [-ctl /tmp/ctl]
//
// ctl 폴더에 넣는 파일로 PC 에서 할 일을 시킨다.
//
//	plug  있는 동안 케이블이 꽂혀 있는 것으로 한다(가상 아이폰은 맥과 창구를 함께 쓴다)
//	hold  있는 동안 PC 가 케이블로 옮기는 중인 것으로 한다
//	send  한 줄에 하나씩 적은 파일을 아이폰으로 보낸다. 읽고 나면 지운다
//	signed  '앱의 번호 때(초)'를 적어 두면, PC 가 그 앱의 사용 허가를 그때까지 연장해 둔 것으로 한다
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"movebox/internal/apple"
	"movebox/internal/cloud"
	"movebox/internal/shelf"
)

type host struct {
	dir, lang string
	ctl       string
	used      chan struct{} // 연결 글이 쓰였다
	mu        sync.Mutex
	b         cloud.Backup
}

func (h *host) Name() string    { return "시험용 PC" }
func (h *host) Lang() string    { return h.lang }
func (h *host) Version() string { return "시험판" }
func (h *host) Behind()         {}
func (h *host) Paired(string)   { h.used <- struct{}{} }

// Signed 는 ctl 폴더의 signed 파일에 적힌 때(초)까지 열리게 해 둔 것으로 한다.
func (h *host) Signed(string) *cloud.Signed {
	b, err := os.ReadFile(filepath.Join(h.ctl, "signed"))
	if h.ctl == "" || err != nil {
		return nil
	}
	app, until, _ := strings.Cut(strings.TrimSpace(string(b)), " ")
	n, _ := strconv.ParseInt(until, 10, 64)
	return &cloud.Signed{App: app, Until: n, Auto: true}
}
func (h *host) Stay()                  {}
func (h *host) Log(f string, a ...any) { log.Printf(f, a...) }
func (h *host) Space() (int64, int64) {
	var st syscall.Statfs_t
	if syscall.Statfs(h.dir, &st) != nil {
		return 0, 0
	}
	return int64(st.Blocks) * int64(st.Bsize), int64(st.Bavail) * int64(st.Bsize)
}

// Backup 은 진짜 아이폰 대신 몇 초 동안 백업하는 시늉을 한다.
func (h *host) Backup(ask cloud.BackupAsk) cloud.Backup {
	h.mu.Lock()
	defer h.mu.Unlock()
	if ask.Do == "start" && h.b.State != "running" && h.b.State != "waiting" {
		h.b = cloud.Backup{State: "waiting", Phone: "시험용 아이폰", Last: h.b.Last, Size: h.b.Size}
		go func() {
			time.Sleep(3 * time.Second)
			for i := range 40 {
				time.Sleep(200 * time.Millisecond)
				h.mu.Lock()
				if h.b.State == "none" {
					h.mu.Unlock()
					return
				}
				h.b.State, h.b.Done, h.b.Bytes, h.b.Files = "running", float64(i)/40, int64(i)*310e6, i*420
				h.mu.Unlock()
			}
			h.mu.Lock()
			h.b.State, h.b.Done, h.b.Last, h.b.Size = "done", 1, time.Now().Unix(), 12.4e9
			h.mu.Unlock()
		}()
	} else if ask.Do == "stop" {
		h.b.State = "none"
	}
	if h.b.State == "" {
		h.b.State = "none"
	}
	return h.b
}

func main() {
	dir := flag.String("dir", "", "드라이브 노릇을 할 폴더")
	link := flag.String("link", "", "연결 글을 적을 파일")
	port := flag.Int("port", 0, "")
	lang := flag.String("lang", "ko", "")
	plain := flag.String("plain", "", "서명을 시험할 때 쓰는, 암호화하지 않는 자리")
	ctl := flag.String("ctl", "", "PC 에서 할 일을 시키는 폴더")
	flag.Parse()
	h := &host{dir: *dir, lang: *lang, ctl: *ctl, used: make(chan struct{}, 100)}
	_ = os.MkdirAll(*dir, 0o755)
	s, err := cloud.New(filepath.Join(*dir, "home"), h)
	if err != nil {
		log.Fatal(err)
	}
	s.Use(cloud.Places{Photos: filepath.Join(*dir, "아이폰 사진"), Files: filepath.Join(*dir, "무브박스", "파일"), People: filepath.Join(*dir, "무브박스", "연락처와 캘린더"), Inner: filepath.Join(*dir, "무브박스", ".movebox")})
	p, err := s.Open(*port)
	if err != nil {
		log.Fatal(err)
	}
	offer := func() string {
		text, err := s.Link()
		if err == nil && *link != "" {
			if err = os.WriteFile(*link+".new", []byte(text), 0o644); err == nil {
				err = os.Rename(*link+".new", *link)
			}
		}
		if err != nil {
			log.Fatal(err)
		}
		return text
	}
	fmt.Println(p, offer())
	go func() {
		for range h.used {
			offer()
		}
	}()
	s.Shelve(shelf.Open(*dir, []string{"아이폰 사진"}, []string{"home"}), shelf.NewPictures(filepath.Join(*dir, "home", "tiles")))
	if *ctl != "" {
		_ = os.MkdirAll(*ctl, 0o755)
		go obey(s, *ctl)
	}
	if *plain != "" {
		log.Fatal(http.ListenAndServe(*plain, s))
	}
	select {}
}

// obey 는 ctl 폴더를 살피며 시키는 일을 한다.
func obey(s *cloud.Server, dir string) {
	has := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
	s.Cable(apple.CableWith(func() ([]apple.Device, error) {
		if has("plug") {
			return []apple.Device{{ID: 1, UDID: "SIMULATOR"}}, nil
		}
		return nil, nil
	}, func(_ apple.Device, port int) (net.Conn, error) {
		return net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", fmt.Sprint(port)), time.Second)
	}, log.Printf))
	for {
		time.Sleep(200 * time.Millisecond)
		s.Hold(has("hold"))
		text, err := os.ReadFile(filepath.Join(dir, "send"))
		if err != nil {
			continue
		}
		_ = os.Remove(filepath.Join(dir, "send"))
		to, last := "", int64(-1)
		for _, k := range s.Keys() {
			if k.Seen > last {
				to, last = k.Device, k.Seen
			}
		}
		paths := []string{}
		for line := range strings.Lines(string(text)) {
			if line = strings.TrimSpace(line); line != "" {
				paths = append(paths, line)
			}
		}
		n, err := s.Send(to, paths)
		log.Printf("보내기 %d개 → %s %v", n, to, err)
	}
}
