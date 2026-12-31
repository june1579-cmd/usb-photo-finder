package cloud

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"

	"movebox/internal/shelf"
)

// PC 에서 아이폰으로 보내기. PC 화면에서 고른 것이 여기에 줄을 서고, 앱이 열려 있을 때 가져가 사진 앱이나 파일에 넣는다.
// 따로 복사해 두지 않는다. 원본의 자리만 적어 두었다가 앱이 가져갈 때 바로 읽고, 원본은 건드리지 않는다.

const Inbox = "inbox/" // 앱이 받아 가는 자리. inbox/<번호>

// Gift 는 아이폰으로 보낼 파일 하나다.
type Gift struct {
	ID    string `json:"i"`
	Name  string `json:"n"`
	Size  int64  `json:"s"`
	At    int64  `json:"t"`           // 고친 때(밀리초). 파일에 찍은 때가 적혀 있으면 앱은 그것을 쓴다
	Kind  string `json:"k"`           // photo, video, file
	Group string `json:"g,omitempty"` // 같은 말이면 라이브 포토의 짝일 수 있다
}

// sending 은 줄에 선 것 하나의 형편이다.
type sending struct {
	Gift
	Path  string `json:"path"`            // 이 PC 안의 자리. 앱에는 알리지 않는다
	To    string `json:"to"`              // 받을 아이폰
	State string `json:"state,omitempty"` // 빈 글이면 기다림, done, failed
	Why   string `json:"why,omitempty"`   // gone, photos, full, bad …
	Got   int64  `json:"-"`
}

// Sent 는 화면에 보일 모습이다.
type Sent struct {
	To     string   `json:"to"`  // 받을 아이폰의 이름
	All    int      `json:"all"` // 이번에 보내는 것
	Done   int      `json:"done"`
	Failed int      `json:"failed"`
	Bytes  int64    `json:"bytes"`
	Got    int64    `json:"got"`
	Going  bool     `json:"going"` // 지금 받아 가는 중
	Why    []string `json:"why"`   // 넣지 못한 까닭들
	Names  []string `json:"names"` // 넣지 못한 것들의 이름
}

type outbox struct {
	mu   sync.Mutex
	file string
	list []*sending
	last time.Time // 앱이 마지막으로 가져간 때
}

const lineMost = 20000 // 한 번에 줄 세울 수 있는 파일

func openOutbox(home string) *outbox {
	b := &outbox{file: in(home, "outbox.json")}
	if data, err := os.ReadFile(b.file); err == nil {
		_ = json.Unmarshal(data, &b.list)
		b.list = slices.DeleteFunc(b.list, func(g *sending) bool { return g == nil || g.State != "" })
	}
	return b
}

func (b *outbox) save() {
	if data, err := json.Marshal(b.list); err == nil {
		_ = writeWhole(b.file, data)
	}
}

// path 는 앱이 받아 갈 파일의 자리다. 줄에 선 것만 열어 준다.
func (b *outbox) path(id string) (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, g := range b.list {
		if g.ID == id && g.State == "" {
			return g.Path, true
		}
	}
	return "", false
}

func hiddenName(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "~$") || ignored(name)
}

// Send 는 파일과 폴더를 아이폰 한 대에 보낼 줄에 세운다. 세운 수를 돌려준다.
func (s *Server) Send(to string, paths []string) (int, error) {
	var add []*sending
	seen := map[string]bool{}
	one := func(p string, st os.FileInfo) error {
		if seen[strings.ToLower(p)] || !st.Mode().IsRegular() {
			return nil
		}
		if len(add) >= lineMost {
			return errors.New("너무 많음")
		}
		seen[strings.ToLower(p)] = true
		name := norm.NFC.String(filepath.Base(p))
		kind := shelf.KindOf(name)
		if kind != shelf.Photo && kind != shelf.Video {
			kind = "file"
		}
		add = append(add, &sending{Gift: Gift{ID: random(8), Name: name, Size: st.Size(), At: st.ModTime().UnixMilli(), Kind: kind}, Path: p, To: to})
		return nil
	}
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			return 0, err
		}
		if !st.IsDir() {
			if err = one(p, st); err != nil {
				return 0, err
			}
			continue
		}
		err = filepath.WalkDir(p, func(at string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // 읽을 수 없는 폴더는 건너뛴다
			}
			if at != p && hiddenName(d.Name()) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if info, err := d.Info(); err == nil && !d.IsDir() {
				return one(at, info)
			}
			return nil
		})
		if err != nil {
			return 0, err
		}
	}
	pairs := map[string][]*sending{} // 같은 폴더의 이름이 같은 사진과 MOV 는 라이브 포토일 수 있다
	for _, g := range add {
		if g.Kind != "file" {
			stem := strings.ToLower(strings.TrimSuffix(g.Path, filepath.Ext(g.Path)))
			pairs[stem] = append(pairs[stem], g)
		}
	}
	for _, p := range pairs {
		if len(p) == 2 && p[0].Kind != p[1].Kind {
			i := 0
			if p[1].Kind == "video" {
				i = 1
			}
			if strings.EqualFold(filepath.Ext(p[i].Path), ".mov") {
				p[0].Group, p[1].Group = p[0].ID, p[0].ID
			}
		}
	}
	b := s.outbox
	b.mu.Lock()
	defer b.mu.Unlock()
	if !slices.ContainsFunc(b.list, func(g *sending) bool { return g.State == "" }) { // 지난번 것은 다 끝났다
		b.list = nil
	}
	waiting := map[string]bool{}
	for _, g := range b.list {
		if g.State == "" {
			waiting[g.To+"|"+strings.ToLower(g.Path)] = true
		}
	}
	add = slices.DeleteFunc(add, func(g *sending) bool { return waiting[g.To+"|"+strings.ToLower(g.Path)] })
	b.list = append(b.list, add...)
	b.save()
	if len(add) > 0 {
		s.log("아이폰으로 보내기: %d개를 줄에 세움", len(add))
	}
	return len(add), nil
}

// Unsend 는 아직 가지 않은 것을 줄에서 뺀다. 이미 받은 것은 아이폰에 그대로 있다.
func (s *Server) Unsend() {
	s.outbox.mu.Lock()
	defer s.outbox.mu.Unlock()
	s.outbox.list = nil
	s.outbox.save()
}

// Sending 은 지금 보내는 모습이다. 보낼 것이 없으면 nil.
func (s *Server) Sending() *Sent {
	b := s.outbox
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.list) == 0 {
		return nil
	}
	out := &Sent{All: len(b.list), Why: []string{}, Names: []string{}}
	device := ""
	for _, g := range b.list {
		out.Bytes += g.Size
		switch g.State {
		case "done":
			out.Done++
			out.Got += g.Size
		case "failed":
			out.Failed++
			out.Got += g.Size
			if !slices.Contains(out.Why, g.Why) {
				out.Why = append(out.Why, g.Why)
			}
			if len(out.Names) < 50 {
				out.Names = append(out.Names, g.Name)
			}
		default:
			out.Got += min(g.Got, g.Size)
		}
		device = g.To
	}
	out.Going = out.Done+out.Failed < out.All && time.Since(b.last) < 15*time.Second
	out.To = s.keys.called(device)
	return out
}

// waiting 은 이 아이폰이 받아 갈 것들이다. 그사이 없어진 파일은 넣지 못한 것으로 적는다.
func (b *outbox) waiting(device string, most int) []Gift {
	b.mu.Lock()
	defer b.mu.Unlock()
	out, lost := []Gift{}, false
	for _, g := range b.list {
		if g.State != "" || g.To != device || len(out) >= most {
			continue
		}
		st, err := os.Stat(g.Path)
		if err != nil {
			g.State, g.Why, lost = "failed", "gone", true
			continue
		}
		g.Size, g.At = st.Size(), st.ModTime().UnixMilli()
		out = append(out, g.Gift)
	}
	if lost {
		b.save()
	}
	return out
}

// left 는 이 아이폰이 받아 갈 것의 수다.
func (b *outbox) left(device string) (n int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, g := range b.list {
		if g.State == "" && g.To == device {
			n++
		}
	}
	return n
}

// told 는 앱이 넣은 것과 넣지 못한 것을 적는다.
func (b *outbox) told(device string, done []string, failed map[string]string) (n int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, g := range b.list {
		if g.To != device || g.State != "" {
			continue
		}
		if slices.Contains(done, g.ID) {
			g.State = "done"
			n++
		} else if why, ok := failed[g.ID]; ok {
			g.State, g.Why = "failed", why
			n++
		}
	}
	b.last = time.Now()
	b.save()
	return n
}

// counting 은 앱이 어디까지 받아 갔는지 센다.
type counting struct {
	io.ReadSeeker
	b  *outbox
	id string
	at int64
}

func (c *counting) Seek(off int64, how int) (int64, error) {
	n, err := c.ReadSeeker.Seek(off, how)
	c.at = n
	return n, err
}

func (c *counting) Read(p []byte) (int, error) {
	n, err := c.ReadSeeker.Read(p)
	c.at += int64(n)
	c.b.mu.Lock()
	c.b.last = time.Now()
	for _, g := range c.b.list {
		if g.ID == c.id {
			g.Got = max(g.Got, c.at)
		}
	}
	c.b.mu.Unlock()
	return n, err
}

func (s *Server) inboxList(w http.ResponseWriter, r *http.Request) error {
	reply(w, s.outbox.waiting(r.Header.Get("X-Movebox-Device"), 500))
	return nil
}

func (s *Server) inboxTold(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Done   []string
		Failed map[string]string
	}
	if json.NewDecoder(http.MaxBytesReader(nil, r.Body, 8<<20)).Decode(&in) != nil {
		return errName
	}
	n := s.outbox.told(r.Header.Get("X-Movebox-Device"), in.Done, in.Failed)
	if len(in.Failed) > 0 {
		s.log("아이폰으로 보내기: 넣지 못한 것 %d개 %v", len(in.Failed), in.Failed)
	}
	reply(w, map[string]int{"n": n})
	return nil
}
