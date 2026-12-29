package cloud

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// 기록장: 사진의 목록, 즐겨찾기, 앨범, 휴지통은 작은 파일로 하나씩 덧붙여 적는다. 고치지 않고 덧붙이기만 하므로 여러 기기가 함께 써도 서로 지우지 않는다.
// 같은 것에 대한 기록이 여럿이면 가장 나중 것이 맞다. 웹하드에도 똑같은 모양으로 둔다. 규격은 docs/store.md 에 있다.

const (
	logDir  = Inner + "log/"
	baseDir = Inner + "base/"
	tileDir = Inner + "thumb/"
	tooMany = 200 // 기록이 이만큼 쌓이면 하나로 합친다
)

// FileNote 는 사진 한 장을 이루는 파일 하나다.
type FileNote struct {
	Key  string `json:"k"`
	Size int64  `json:"n"`
	Sum  string `json:"h,omitempty"` // SHA-256
	Role string `json:"r"`           // photo, video, live, edited, editedvideo, raw
}

// TileNote 는 작은 사진이 든 자리다. 여러 장을 한 파일에 이어 적는다.
type TileNote struct {
	Key string `json:"k"`
	At  int64  `json:"a"`
	N   int64  `json:"n"`
}

// Op 는 기록 한 줄이다.
type Op struct {
	O     string     `json:"o"`
	ID    string     `json:"id,omitempty"`
	Album string     `json:"album,omitempty"`
	On    bool       `json:"on,omitempty"`
	At    int64      `json:"at"` // 밀리초
	Name  string     `json:"name,omitempty"`
	Taken int64      `json:"taken,omitempty"` // 찍은 때(밀리초)
	TZ    int        `json:"tz,omitempty"`    // 찍은 곳의 시차(초)
	Kind  int        `json:"kind,omitempty"`  // 0 사진, 1 동영상, 2 라이브 포토
	W     int        `json:"w,omitempty"`
	H     int        `json:"h,omitempty"`
	Secs  float64    `json:"secs,omitempty"`
	Files []FileNote `json:"files,omitempty"`
	Thumb *TileNote  `json:"thumb,omitempty"`
	By    string     `json:"by,omitempty"` // 누가 넣었는지
}

func (o Op) key() string {
	if o.O == "in" {
		return "in:" + o.Album + ":" + o.ID
	}
	return o.O + ":" + o.ID
}

type page struct {
	V      int               `json:"v"`
	Device string            `json:"device"`
	Ops    []json.RawMessage `json:"ops"`
}

type noted struct {
	at  int64
	raw json.RawMessage
}

// book 은 기록장을 모두 합친 것이다.
type book struct {
	read   map[string]bool // 읽은 기록의 이름
	now    map[string]noted
	photos map[string]Op
}

func newBook() *book {
	return &book{read: map[string]bool{}, now: map[string]noted{}, photos: map[string]Op{}}
}

func (b *book) apply(raw json.RawMessage) {
	var o Op
	if json.Unmarshal(raw, &o) != nil || o.O == "" {
		return
	}
	k := o.key()
	if old, ok := b.now[k]; ok && old.at > o.At {
		return
	}
	b.now[k] = noted{o.At, raw}
	if o.O == "photo" {
		b.photos[o.ID] = o
	}
}

// alive 는 지금 있는 사진인지 본다.
func (b *book) alive(id string) bool {
	p, ok := b.photos[id]
	return ok && b.now["gone:"+id].at < p.At
}

func stamp(t time.Time) string {
	return strings.Replace(t.UTC().Format("20060102150405.000"), ".", "", 1)
}

// load 는 드라이브의 기록장에서 아직 읽지 않은 것을 읽는다. 기록의 수를 돌려준다.
func (s *Server) load(b *book) (logs int, err error) {
	inner := s.where().Inner
	for _, dir := range []string{"base", "log"} {
		list, err := os.ReadDir(filepath.Join(inner, dir))
		if err != nil {
			if s.away() {
				return 0, errAway
			}
			continue
		}
		for _, d := range list {
			if !strings.HasSuffix(d.Name(), ".json") {
				continue
			}
			if dir == "log" {
				logs++
			}
			name := dir + "/" + d.Name()
			if b.read[name] {
				continue
			}
			data, err := os.ReadFile(filepath.Join(inner, dir, d.Name()))
			if err != nil {
				continue
			}
			var p page
			if json.Unmarshal(data, &p) == nil {
				for _, o := range p.Ops {
					b.apply(o)
				}
			}
			b.read[name] = true
		}
	}
	return logs, nil
}

// note 는 기록 하나를 덧붙인다.
func (s *Server) note(b *book, ops []Op) error {
	p := page{V: 1, Device: "pc"}
	for _, o := range ops {
		raw, err := json.Marshal(o)
		if err != nil {
			return err
		}
		p.Ops = append(p.Ops, raw)
	}
	name := stamp(time.Now()) + "_pc_" + random(2) + ".json"
	if err := s.writeInner("log", name, p); err != nil {
		return err
	}
	for _, raw := range p.Ops {
		b.apply(raw)
	}
	b.read["log/"+name] = true
	return nil
}

func (s *Server) writeInner(dir, name string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.putInner(Inner+dir+"/"+name, data)
}

func (s *Server) putInner(key string, data []byte) error {
	in, err := s.inbox(key)
	if err != nil {
		return err
	}
	got, err := s.receive(in, strings.NewReader(string(data)), checks{size: int64(len(data))})
	if err != nil {
		return err
	}
	if _, err = s.place(got.temp, key, time.Time{}, false); err != nil {
		os.Remove(got.temp)
	}
	return err
}

// gather 는 쌓인 기록을 하나로 합치고, 합친 것에 들어간 기록만 지운다.
func (s *Server) gather(b *book) error {
	inner := s.where().Inner
	old := []string{}
	for name := range b.read {
		old = append(old, name)
	}
	keys := make([]string, 0, len(b.now))
	for k := range b.now {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	p := page{V: 1, Device: "pc"}
	for _, k := range keys {
		p.Ops = append(p.Ops, b.now[k].raw)
	}
	name := stamp(time.Now()) + "_pc.json"
	if err := s.writeInner("base", name, p); err != nil {
		return err
	}
	for _, n := range old {
		_ = os.Remove(filepath.Join(inner, filepath.FromSlash(n)))
		delete(b.read, n)
	}
	b.read["base/"+name] = true
	s.log("앱 서버: 기록 %d개를 하나로 합침 (%d줄)", len(old), len(p.Ops))
	return nil
}

// stemOf 는 파일 이름에서 사진의 번호를 얻는다. photos/2026-12/20261229_113000_IMG_0001.HEIC → 2026-12/20261229_113000_IMG_0001
func stemOf(key string) string {
	rel := strings.TrimPrefix(key, Photos)
	dir, name := path.Split(rel)
	return dir + stemName(name)
}
