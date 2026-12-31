package cloud

import (
	"math"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"movebox/internal/library"
	"movebox/internal/mover"
	"movebox/internal/preview"
)

// 색인: 케이블로 옮겨 둔 사진도 앱에서 보이게, 폴더를 훑어 기록장에 올리고 작은 사진을 만든다.
// 사용자가 탐색기에서 지우거나 넣은 것도 다음에 훑을 때 따라간다. 사진 파일은 건드리지 않는다.

type index struct {
	s       *Server
	mu      sync.Mutex
	book    *book
	turn    int // 드라이브를 바꿀 때마다 늘어난다
	ready   int
	waiting int
}

func newIndex(s *Server) *index { return &index{s: s, book: newBook()} }

func (x *index) reset() {
	x.mu.Lock()
	x.book, x.ready, x.waiting = newBook(), 0, 0
	x.turn++
	x.mu.Unlock()
}

func (x *index) progress() (ready, waiting int) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.ready, x.waiting
}

func (x *index) set(turn, ready, waiting int) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.turn != turn {
		return false
	}
	x.ready, x.waiting = ready, waiting
	return true
}

func (x *index) run() {
	for {
		again := x.pass()
		wait := 10 * time.Minute
		if again {
			wait = time.Minute
		}
		select {
		case <-x.s.quit:
			return
		case <-x.s.wake:
			time.Sleep(2 * time.Second) // 여럿을 한꺼번에 올릴 때 모아서 한다
			select {
			case <-x.s.wake:
			default:
			}
		case <-time.After(wait):
		}
	}
}

func stemName(name string) string {
	stem, _ := mover.Stem(name)
	return stem
}

// shot 은 폴더에서 찾은 사진 한 장이다.
type shot struct {
	id    string
	at    time.Time
	files []FileNote
}

func (t shot) pick(roles ...string) *FileNote {
	for _, r := range roles {
		for i := range t.files {
			if t.files[i].Role == r {
				return &t.files[i]
			}
		}
	}
	return nil
}

// look 은 사진 폴더 전체를 훑어 한 장씩 묶는다.
func (x *index) look() (map[string]*shot, error) {
	all := map[string]*shot{}
	err := x.s.list(Photos, false, "", func(e entry) bool {
		name := path.Base(e.key)
		if !library.IsMedia(name) {
			return true
		}
		id := stemOf(e.key)
		t := all[id]
		if t == nil {
			t = &shot{id: id, at: e.at}
			all[id] = t
		}
		_, edited := mover.Stem(name)
		role := "photo"
		switch video := library.IsVideo(name); {
		case video && edited:
			role = "editedvideo"
		case video:
			role = "video"
		case edited:
			role = "edited"
		case library.IsRaw(name):
			role = "raw"
		}
		t.files = append(t.files, FileNote{Key: e.key, Size: e.size, Role: role})
		return true
	})
	for _, t := range all { // 사진과 같은 이름의 동영상은 라이브 포토의 움직이는 부분이다
		if t.pick("photo", "raw") != nil {
			if v := t.pick("video"); v != nil {
				v.Role = "live"
			}
		}
		slices.SortFunc(t.files, func(a, b FileNote) int { return strings.Compare(a.Key, b.Key) })
	}
	return all, err
}

func same(a, b []FileNote) bool {
	return slices.EqualFunc(a, b, func(x, y FileNote) bool { return x.Key == y.Key && x.Size == y.Size })
}

const batch = 60

// pass 는 한 차례 훑는다. 조금 뒤에 다시 볼 것이 있으면 참을 돌려준다.
func (x *index) pass() (again bool) {
	s := x.s
	x.mu.Lock()
	b, turn := x.book, x.turn
	x.mu.Unlock()
	if s.where().Inner == "" || s.away() {
		return false
	}
	logs, err := s.load(b)
	if err != nil {
		return false
	}
	found, err := x.look()
	if err != nil {
		return false
	}
	now := time.Now()
	s.mu.Lock()
	for id, at := range s.recent {
		if now.Sub(at) > 15*time.Minute {
			delete(s.recent, id)
		}
	}
	fresh := make(map[string]bool, len(s.recent))
	for id := range s.recent {
		fresh[id] = true
	}
	s.mu.Unlock()

	var todo []*shot
	alive := 0
	for id, t := range found {
		p := b.photos[id]
		known := b.alive(id)
		if known {
			alive++
		}
		if fresh[id] && !known { // 앱이 올리는 중이다. 앱이 직접 적는다
			again = true
			continue
		}
		sorted := slices.SortedFunc(slices.Values(p.Files), func(a, b FileNote) int { return strings.Compare(a.Key, b.Key) })
		if !known || !fresh[id] && !same(sorted, t.files) || p.Thumb == nil && p.By == "" {
			todo = append(todo, t)
		}
	}
	var lost []Op
	for id := range b.photos {
		if b.alive(id) && found[id] == nil && !fresh[id] {
			lost = append(lost, Op{O: "gone", ID: id, At: now.UnixMilli()})
		}
	}
	if len(lost) > 0 && len(found) > 0 && (len(lost) < 100 || len(lost) < len(found)) { // 폴더를 통째로 잃어버린 것처럼 보이면 드라이브 쪽 문제일 수 있어 그대로 둔다
		if err = s.note(b, lost); err != nil {
			return false
		}
		s.log("앱 서버: 드라이브에서 사라진 사진 %d장을 목록에서 뺌", len(lost))
	}
	if !x.set(turn, alive, len(todo)) {
		return false
	}
	slices.SortFunc(todo, func(a, b *shot) int { return strings.Compare(b.id, a.id) }) // 요즘 것부터
	began, total := time.Now(), len(todo)
	for len(todo) > 0 {
		select {
		case <-s.quit:
			return false
		default:
		}
		n := min(batch, len(todo))
		if err = x.add(b, todo[:n], now); err != nil {
			s.log("앱 서버: 목록 만들기를 멈춤: %v", err)
			return false
		}
		todo = todo[n:]
		alive += n
		if !x.set(turn, min(alive, len(found)), len(todo)) { // 그사이 드라이브를 바꿨다
			return false
		}
		logs++
	}
	if total > 0 {
		s.log("앱 서버: 사진 %d장을 목록에 올림 · %.1f초", total, time.Since(began).Seconds())
	}
	if logs > tooMany {
		if err = s.gather(b); err != nil {
			s.log("앱 서버: 기록을 합치지 못함: %v", err)
		}
	}
	return again
}

var dated = regexp.MustCompile(`^(\d{8}_\d{6})_(.+)$`)

// add 는 사진 여러 장의 작은 사진을 만들어 한 파일에 적고 기록장에 올린다.
func (x *index) add(b *book, list []*shot, now time.Time) error {
	ops, tiles := make([]Op, len(list)), make([][]byte, len(list))
	var wg sync.WaitGroup
	line := make(chan int)
	for range min(2, max(1, runtime.NumCPU()/2)) {
		wg.Go(func() {
			for i := range line {
				x.s.yield(1500 * time.Millisecond)
				ops[i], tiles[i] = x.one(list[i])
			}
		})
	}
	for i := range list {
		line <- i
	}
	close(line)
	wg.Wait()
	name := tileDir + stamp(time.Now()) + "_pc_" + random(2) + ".bin"
	var all []byte
	for i := range ops {
		ops[i].At = now.UnixMilli()
		if old, ok := b.now["gone:"+ops[i].ID]; ok && old.at >= ops[i].At {
			ops[i].At = old.at + 1
		}
		if old, ok := b.photos[ops[i].ID]; ok && old.At >= ops[i].At {
			ops[i].At = old.At + 1
		}
		if len(tiles[i]) > 0 {
			ops[i].Thumb = &TileNote{name, int64(len(all)), int64(len(tiles[i]))}
			all = append(all, tiles[i]...)
		}
	}
	if len(all) > 0 {
		if err := x.s.putInner(name, all); err != nil {
			return err
		}
	}
	return x.s.note(b, ops)
}

// yield 는 앱이 파일을 주고받는 동안 비켜 준다. 외장하드는 여러 곳을 한꺼번에 읽고 쓰면 모두 느려진다. 그래도 most 보다 오래 기다리지는 않는다.
func (s *Server) yield(most time.Duration) {
	for end := time.Now().Add(most); s.live.Load() > 0 && time.Now().Before(end); {
		time.Sleep(40 * time.Millisecond)
	}
}

func (x *index) one(t *shot) (o Op, tile []byte) {
	first := t.files[0]
	if p := t.pick("photo", "video", "raw", "edited", "editedvideo"); p != nil {
		first = *p
	}
	name := path.Base(first.Key)
	o = Op{O: "photo", ID: t.id, Name: name, Files: t.files, By: "pc"}
	at := t.at
	if m := dated.FindStringSubmatch(name); m != nil {
		o.Name = m[2]
		if wall, err := time.ParseInLocation("20060102_150405", m[1], time.Local); err == nil && wall.Sub(at).Abs() > 26*time.Hour { // 이름의 날짜와 파일의 날짜가 많이 다르면 이름을 믿는다
			at = wall
		}
	}
	o.Taken = at.UnixMilli()
	_, o.TZ = at.In(time.Local).Zone()
	if t.pick("live") != nil {
		o.Kind = 2
	} else if t.pick("photo", "raw", "edited") == nil {
		o.Kind = 1
	}
	show := first
	if p := t.pick("edited", "editedvideo"); p != nil { // 편집한 모습을 보인다
		show = *p
	}
	f, st, err := x.s.open(show.Key)
	if err != nil {
		return o, nil
	}
	defer f.Close()
	if w, h, secs, err := preview.Look(show.Key, f, st.Size()); err == nil || secs > 0 {
		o.W, o.H, o.Secs = w, h, math.Round(secs*10)/10
	}
	tile, _ = preview.Tile(show.Key, f, st.Size())
	if tile == nil && t.pick("photo") != nil && show.Key != first.Key {
		if g, st, err := x.s.open(first.Key); err == nil {
			tile, _ = preview.Tile(first.Key, g, st.Size())
			g.Close()
		}
	}
	return o, tile
}
