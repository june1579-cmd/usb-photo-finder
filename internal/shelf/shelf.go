// Package shelf 는 드라이브에 있는 모든 파일의 목록이다. PC 화면과 아이폰 앱이 함께 쓴다. 읽기만 하고 아무것도 바꾸지 않는다.
package shelf

import (
	"cmp"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/unicode/norm"

	"movebox/internal/library"
)

// 파일의 종류
const (
	Photo = "photo"
	Video = "video"
	Doc   = "doc"
	Audio = "audio"
	Etc   = "etc"
)

// Kinds 는 화면에 보이는 순서다.
var Kinds = []string{Photo, Video, Doc, Audio, Etc}

var kinds = func() map[string]uint8 {
	m := map[string]uint8{}
	for i, list := range []string{
		".jpg .jpeg .png .heic .heif .hif .gif .webp .bmp .tif .tiff .avif .svg .psd .dng .cr2 .cr3 .nef .arw .raf .orf .rw2",
		".mp4 .mov .m4v .avi .mkv .wmv .webm .mts .m2ts .mpg .mpeg .3gp .flv .ts .vob .insv .lrv",
		".pdf .hwp .hwpx .doc .docx .xls .xlsx .ppt .pptx .txt .md .csv .rtf .odt .ods .odp .pages .numbers .key .epub .html .htm .log .json .xml .srt",
		".mp3 .m4a .wav .flac .aac .ogg .wma .opus .aiff .aif .mid",
	} {
		for _, ext := range strings.Fields(list) {
			m[ext] = uint8(i)
		}
	}
	return m
}()

// KindOf 는 이름으로 종류를 안다.
func KindOf(name string) string { return Kinds[kindOf(name)] }

func kindOf(name string) uint8 {
	if k, ok := kinds[strings.ToLower(path.Ext(name))]; ok {
		return k
	}
	switch {
	case library.IsVideo(name):
		return 1
	case library.IsMedia(name):
		return 0
	}
	return uint8(len(Kinds) - 1)
}

// Item 은 파일 하나다.
type Item struct {
	Path string `json:"p"` // 드라이브 안의 자리. 빗금(/)으로 나눈다
	Size int64  `json:"n"`
	At   int64  `json:"t"` // 고친 때(초). 옮긴 사진은 찍은 때다
	Kind string `json:"k"`
}

// Folder 는 폴더 하나와 그 안의 모든 파일을 더한 것이다.
type Folder struct {
	Path  string `json:"p"`
	Count int    `json:"c"`
	Size  int64  `json:"n"`
	At    int64  `json:"t"` // 안에서 가장 새 파일의 때
}

type line struct {
	dir  int32 // dirs 의 자리
	kind uint8
	name string
	size int64
	at   int64
}

// Query 는 무엇을 어떤 순서로 볼지다.
type Query struct {
	Kind  string `json:"kind"`  // 빈 글이면 모두
	Where string `json:"where"` // moved: 옮긴 사진 폴더 안, rest: 그 밖, 빈 글이면 모두
	Dir   string `json:"dir"`   // 이 폴더 안. 빈 글이면 드라이브 전체
	Tree  bool   `json:"tree"`  // 폴더별로 본다: Dir 바로 아래의 폴더와 파일만
	Find  string `json:"find"`  // 이름에 든 말
	Sort  string `json:"sort"`  // date, name, size, kind
	Up    bool   `json:"up"`    // 옛것, 작은 것, 가나다부터
	From  int    `json:"from"`
	Most  int    `json:"most"`
}

// Page 는 목록의 한 토막이다.
type Page struct {
	V       int64          `json:"v"`      // 목록이 바뀌면 달라진다
	Busy    bool           `json:"busy"`   // 드라이브를 살피는 중
	Seen    int            `json:"seen"`   // 지금까지 살핀 파일
	Total   int            `json:"total"`  // 조건에 맞는 파일
	Bytes   int64          `json:"bytes"`  // 폴더별로 볼 때는 아래 폴더에 든 것까지
	Own     int64          `json:"own"`    // 그 가운데 Total 에 드는 것만
	Counts  map[string]int `json:"counts"` // 종류마다의 수. 종류 말고 다른 조건만 본다
	Folders []Folder       `json:"folders"`
	Items   []Item         `json:"items"`
	Gone    bool           `json:"gone"` // 드라이브를 읽을 수 없다
}

// Shelf 는 드라이브 하나의 목록이다.
type Shelf struct {
	Root  string
	moved []string        // 옮긴 사진 폴더들
	hide  map[string]bool // 보이지 않을 폴더들
	quit  chan struct{}
	once  sync.Once

	mu     sync.Mutex
	dirs   []string   // 폴더들의 자리. 0 은 드라이브의 맨 위(빈 글)
	spans  [][2]int32 // 폴더마다 list 의 어디부터 어디까지인지
	list   []line
	at     map[string]int32 // 폴더 → dirs 의 자리
	v      int64
	ready  bool // 한 번은 끝까지 살폈다
	busy   bool
	seen   int
	gone   bool
	walked time.Time
	took   time.Duration // 끝까지 살피는 데 걸린 시간
	dirty  bool          // 무브박스가 무엇을 넣거나 지웠다
	made   []answer
}

type answer struct {
	q      Query // From, Most 는 0
	v      int64
	ids    []int32
	dirs   []Folder
	bytes  int64
	own    int64
	counts map[string]int
}

// Open 은 드라이브의 목록을 만들 준비를 한다. moved 와 hide 는 드라이브 안의 자리다.
func Open(root string, moved, hide []string) *Shelf {
	s := &Shelf{Root: root, hide: map[string]bool{}, quit: make(chan struct{})}
	for _, m := range moved {
		if m = fold(m); m != "" && m != "." {
			s.moved = append(s.moved, m)
		}
	}
	for _, h := range hide {
		if h = fold(h); h != "" && h != "." {
			s.hide[h] = true
		}
	}
	return s
}

// Close 는 살피던 것을 그만둔다.
func (s *Shelf) Close() { s.once.Do(func() { close(s.quit) }) }

// fold 는 견주기 좋게 한 모양으로 만든 자리다. 맥에서 온 한글은 자모로 풀려 있기도 하다.
func fold(p string) string {
	p = strings.Trim(strings.ReplaceAll(p, `\`, "/"), "/")
	return strings.ToLower(norm.NFC.String(p))
}

func skipped(name string) bool {
	switch strings.ToLower(name) {
	case "$recycle.bin", "system volume information", "thumbs.db", "desktop.ini", "found.000", "lost+found", "pagefile.sys", "hiberfil.sys", "swapfile.sys":
		return true
	}
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "~$") || strings.HasSuffix(name, ".movebox-part") || strings.HasSuffix(name, ".moving")
}

const (
	stale = 45 * time.Second // 보고 있는 동안 이만큼 지나면 다시 살핀다. 살피는 데 오래 걸리는 드라이브는 더 드물게 한다
	brisk = 6 * time.Second  // 바뀐 것을 알 때
	hurry = 2 * time.Second  // 처음 살필 때는 이만큼마다 지금까지 본 것을 보인다
)

// Touch 는 무브박스가 드라이브에 무엇을 넣거나 지웠음을 알린다. 다음에 볼 때 다시 살핀다.
func (s *Shelf) Touch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dirty = true
}

// look 은 오래된 목록이면 뒤에서 다시 살핀다. s.mu 를 쥔 채 부른다.
func (s *Shelf) look() {
	wait := max(stale, 20*s.took)
	if s.dirty {
		wait = max(brisk, 5*s.took)
	}
	if s.busy || s.ready && time.Since(s.walked) < wait {
		return
	}
	s.busy, s.seen, s.dirty = true, 0, false
	go s.walk()
}

func (s *Shelf) walk() {
	began, told := time.Now(), time.Now()
	dirs, spans, list := []string{""}, [][2]int32{{}}, []line{}
	ok := true
	stopped := func() bool {
		select {
		case <-s.quit:
			return true
		default:
			return false
		}
	}
	var into func(at int32, depth int)
	into = func(at int32, depth int) {
		if stopped() || depth > 60 {
			return
		}
		all, err := os.ReadDir(filepath.Join(s.Root, filepath.FromSlash(dirs[at])))
		if err != nil && at == 0 {
			ok = false
			return
		}
		var below []int32
		first := int32(len(list))
		for _, d := range all {
			name := d.Name()
			if skipped(name) || d.Type()&(fs.ModeSymlink|fs.ModeIrregular|fs.ModeDevice|fs.ModeNamedPipe|fs.ModeSocket) != 0 {
				continue
			}
			info, err := d.Info()
			if err != nil || secret(info) {
				continue
			}
			if d.IsDir() {
				p := name
				if dirs[at] != "" {
					p = dirs[at] + "/" + name
				}
				if !s.hide[fold(p)] {
					dirs, spans = append(dirs, p), append(spans, [2]int32{})
					below = append(below, int32(len(dirs)-1))
				}
				continue
			}
			list = append(list, line{at, kindOf(name), name, info.Size(), info.ModTime().Unix()})
		}
		spans[at] = [2]int32{first, int32(len(list))}
		if time.Since(told) > hurry/4 {
			told = time.Now()
			s.mu.Lock()
			if s.seen = len(list); !s.ready && time.Since(s.walked) > hurry { // 처음이면 기다리지 않게 본 데까지 보인다
				s.take(slices.Clone(dirs), slices.Clone(spans), slices.Clone(list))
				s.walked = time.Now()
			}
			s.mu.Unlock()
		}
		for _, b := range below {
			into(b, depth+1)
		}
	}
	s.mu.Lock()
	if !s.ready {
		s.walked = began
	}
	s.mu.Unlock()
	into(0, 0)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.busy = false
	if stopped() {
		return
	}
	if s.gone = !ok; !ok {
		s.walked = time.Now().Add(-stale + 3*time.Second) // 드라이브가 돌아오는지 곧 다시 본다
		if s.ready || len(s.list) > 0 {
			s.take(nil, nil, nil)
			s.ready = false
		}
		return
	}
	s.seen, s.ready, s.walked, s.took = len(list), true, time.Now(), time.Since(began)
	if !slices.Equal(dirs, s.dirs) || !slices.Equal(list, s.list) {
		s.take(dirs, spans, list)
	}
}

// take 는 새 목록으로 바꾼다. s.mu 를 쥔 채 부른다.
func (s *Shelf) take(dirs []string, spans [][2]int32, list []line) {
	s.dirs, s.spans, s.list, s.made = dirs, spans, list, nil
	s.at = make(map[string]int32, len(dirs))
	for i, d := range dirs {
		s.at[fold(d)] = int32(i)
	}
	s.v = max(s.v+1, time.Now().UnixMilli())
}

func (s *Shelf) path(i int32) string {
	l := &s.list[i]
	if d := s.dirs[l.dir]; d != "" {
		return d + "/" + l.name
	}
	return l.name
}

// Ask 는 조건에 맞는 것을 한 토막 돌려준다.
func (s *Shelf) Ask(q Query) Page {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
	a := s.answer(q)
	p := Page{V: s.v, Busy: s.busy && !s.ready, Seen: max(s.seen, len(s.list)), Total: len(a.ids), Bytes: a.bytes, Own: a.own, Counts: a.counts, Gone: s.gone, Folders: []Folder{}, Items: []Item{}}
	from, most := max(0, q.From), min(max(1, q.Most), 2000)
	if from == 0 {
		p.Folders = append(p.Folders, a.dirs...)
	}
	for _, i := range a.ids[min(from, len(a.ids)):min(from+most, len(a.ids))] {
		l := &s.list[i]
		p.Items = append(p.Items, Item{s.path(i), l.size, l.at, Kinds[l.kind]})
	}
	return p
}

// answer 는 고르고 줄 세운 결과다. 스크롤하는 동안 되풀이하지 않게 몇 개를 기억한다.
func (s *Shelf) answer(q Query) answer {
	q.From, q.Most, q.Find, q.Dir = 0, 0, strings.TrimSpace(strings.ToLower(norm.NFC.String(q.Find))), fold(q.Dir)
	for _, a := range s.made {
		if a.v == s.v && a.q == q {
			return a
		}
	}
	a := answer{q: q, v: s.v, counts: map[string]int{}}
	in := make([]bool, len(s.dirs)) // 이 폴더의 파일을 보일지
	folders := map[string]*Folder{}
	owner := make([]*Folder, len(s.dirs))
	for i, d := range s.dirs {
		f := fold(d)
		moved := slices.ContainsFunc(s.moved, func(m string) bool { return f == m || strings.HasPrefix(f, m+"/") })
		if q.Where == "moved" && !moved || q.Where == "rest" && moved {
			continue
		}
		if q.Dir != "" && f != q.Dir && !strings.HasPrefix(f, q.Dir+"/") {
			continue
		}
		if !q.Tree || f == q.Dir || q.Find != "" { // 찾을 때는 아래 폴더까지 다 본다
			in[i] = true
			continue
		}
		rest := strings.TrimPrefix(strings.TrimPrefix(f, q.Dir), "/") // Dir 바로 아래 폴더에 더한다
		first, _, _ := strings.Cut(rest, "/")
		if folders[first] == nil {
			depth := 0
			if q.Dir != "" {
				depth = strings.Count(q.Dir, "/") + 1
			}
			folders[first] = &Folder{Path: strings.Join(strings.SplitN(d, "/", depth+2)[:depth+1], "/")}
		}
		owner[i] = folders[first]
	}
	kind := slices.Index(Kinds, q.Kind)
	for i := range s.list {
		l := &s.list[i]
		if !in[l.dir] && owner[l.dir] == nil || q.Find != "" && !strings.Contains(strings.ToLower(norm.NFC.String(l.name)), q.Find) {
			continue
		}
		a.counts[Kinds[l.kind]]++
		if kind >= 0 && int(l.kind) != kind {
			continue
		}
		a.bytes += l.size
		if f := owner[l.dir]; f != nil {
			f.Count++
			f.Size += l.size
			f.At = max(f.At, l.at)
			continue
		}
		a.own += l.size
		a.ids = append(a.ids, int32(i))
	}
	s.order(a.ids, q)
	for _, f := range folders {
		if f.Count > 0 || kind < 0 {
			a.dirs = append(a.dirs, *f)
		}
	}
	slices.SortFunc(a.dirs, func(x, y Folder) int {
		c := 0
		switch q.Sort {
		case "size":
			c = cmp.Compare(x.Size, y.Size)
		case "name", "kind":
		default:
			c = cmp.Compare(x.At, y.At)
		}
		if c == 0 {
			if c = Natural(path.Base(x.Path), path.Base(y.Path)); q.Sort != "name" {
				return c
			}
		}
		if !q.Up {
			c = -c
		}
		return c
	})
	if s.made = append(s.made, a); len(s.made) > 8 {
		s.made = s.made[1:]
	}
	return a
}

func (s *Shelf) order(ids []int32, q Query) {
	type row struct {
		id  int32
		low string // 소문자 이름. 견줄 때마다 만들지 않는다
		ext string
	}
	rows := make([]row, len(ids))
	for i, id := range ids {
		if rows[i] = (row{id: id, low: strings.ToLower(norm.NFC.String(s.list[id].name))}); q.Sort == "kind" {
			rows[i].ext = path.Ext(rows[i].low)
		}
	}
	slices.SortFunc(rows, func(a, b row) int {
		x, y, c := &s.list[a.id], &s.list[b.id], 0
		switch q.Sort {
		case "name":
			c = natural(a.low, b.low)
		case "size":
			c = cmp.Compare(x.size, y.size)
		case "kind":
			c = cmp.Or(cmp.Compare(x.kind, y.kind), cmp.Compare(a.ext, b.ext))
		default:
			c = cmp.Compare(x.at, y.at)
		}
		if !q.Up {
			c = -c
		}
		return cmp.Or(c, natural(a.low, b.low), cmp.Compare(s.dirs[x.dir], s.dirs[y.dir]), cmp.Compare(a.id, b.id))
	})
	for i := range rows {
		ids[i] = rows[i].id
	}
}

// Natural 은 사람이 보기에 자연스러운 이름 순서다. IMG_2 가 IMG_10 보다 앞이다.
func Natural(a, b string) int {
	return natural(strings.ToLower(norm.NFC.String(a)), strings.ToLower(norm.NFC.String(b)))
}

func natural(a, b string) int {
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if digit(a[i]) && digit(b[j]) {
			for i < len(a) && a[i] == '0' {
				i++
			}
			for j < len(b) && b[j] == '0' {
				j++
			}
			p, q := i, j
			for i < len(a) && digit(a[i]) {
				i++
			}
			for j < len(b) && digit(b[j]) {
				j++
			}
			if c := cmp.Or(cmp.Compare(i-p, j-q), cmp.Compare(a[p:i], b[q:j])); c != 0 {
				return c
			}
			continue
		}
		if a[i] != b[j] {
			return cmp.Compare(a[i], b[j])
		}
		i++
		j++
	}
	return cmp.Or(cmp.Compare(len(a)-i, len(b)-j), cmp.Compare(len(a), len(b)))
}

// Find 는 목록에 있는 파일의 진짜 자리를 돌려준다. 목록에 없는 것은 열어 주지 않으므로 드라이브 밖이나 숨은 폴더로 나갈 수 없다.
func (s *Shelf) Find(p string) (full string, ok bool) {
	key := fold(p)
	dir, name := "", key
	if i := strings.LastIndexByte(key, '/'); i >= 0 {
		dir, name = key[:i], key[i+1:]
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if d, ok := s.at[dir]; ok && name != "" {
		for i := s.spans[d][0]; i < s.spans[d][1]; i++ {
			if n := s.list[i].name; len(n) < 3*len(name)+3 && fold(n) == name {
				return filepath.Join(s.Root, filepath.FromSlash(s.path(i))), true
			}
		}
	}
	s.look()
	return "", false
}

// Wait 는 처음 살피기를 마칠 때까지 기다린다. 시험과 첫 요청에서 쓴다.
func (s *Shelf) Wait(most time.Duration) bool {
	for end := time.Now().Add(most); ; time.Sleep(20 * time.Millisecond) {
		s.mu.Lock()
		s.look()
		done := s.ready && !s.busy
		s.mu.Unlock()
		if done || time.Now().After(end) {
			return done
		}
	}
}
