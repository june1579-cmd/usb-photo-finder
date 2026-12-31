package cloud

import (
	"net/http"
	"os"
	"strconv"
	"strings"

	"movebox/internal/shelf"
)

// 드라이브의 모든 파일 보기. 앱은 보고, 재생하고, 가져갈 수만 있다. 무브박스가 쓰는 네 자리 밖의 것은 바꾸거나 지우지 못한다.

const Drive = "drive/" // drive/자료/영상.mp4 → D:\자료\영상.mp4. 읽기만 한다

// Shelve 는 앱에 보일 드라이브의 목록을 정한다. 드라이브가 빠지면 nil 을 넣는다.
func (s *Server) Shelve(x *shelf.Shelf, p *shelf.Pictures) {
	s.mu.Lock()
	s.shelf, s.pictures = x, p
	s.mu.Unlock()
}

func (s *Server) shelved() (*shelf.Shelf, *shelf.Pictures) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.shelf, s.pictures
}

// Hold 는 PC 가 케이블로 옮기는 동안 앱이 사진을 올리지 않고 기다리게 한다. 두 곳에서 한꺼번에 적으면 같은 사진이 두 벌이 될 수 있다.
func (s *Server) Hold(on bool) {
	if s.held.Swap(on) != on && !on {
		s.nudge()
	}
}

func (s *Server) busy(key string) error {
	if s.held.Load() && strings.HasPrefix(key, Photos) {
		return errBusy
	}
	return nil
}

// locate 는 읽기만 하는 자리(드라이브 전체, 아이폰으로 보낼 것)의 진짜 자리를 찾는다.
func (s *Server) locate(key string) (string, error) {
	if rest, ok := strings.CutPrefix(key, Drive); ok {
		x, _ := s.shelved()
		if x == nil {
			return "", errAway
		}
		if at, ok := x.Find(rest); ok {
			return at, nil
		}
		return "", errMissing
	}
	if id, ok := strings.CutPrefix(key, Inbox); ok {
		if at, ok := s.outbox.path(id); ok {
			return at, nil
		}
		return "", errMissing
	}
	return s.where().path(key)
}

func (s *Server) drivePage(w http.ResponseWriter, r *http.Request) error {
	x, _ := s.shelved()
	if x == nil {
		return errAway
	}
	v := r.URL.Query()
	n := func(k string) int { i, _ := strconv.Atoi(v.Get(k)); return i }
	reply(w, x.Ask(shelf.Query{Kind: v.Get("kind"), Where: v.Get("where"), Dir: v.Get("dir"), Tree: v.Get("tree") == "1", Find: v.Get("find"), Sort: v.Get("sort"), Up: v.Get("up") == "1", From: n("from"), Most: n("most")}))
	return nil
}

func (s *Server) driveTile(w http.ResponseWriter, key string) error {
	at, err := s.locate(key)
	if err != nil {
		return err
	}
	_, p := s.shelved()
	if p == nil {
		return errAway
	}
	b, err := p.Get(at)
	if err != nil {
		if os.IsNotExist(err) && s.away() {
			return errAway
		}
		return errMissing
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = w.Write(b)
	return nil
}
