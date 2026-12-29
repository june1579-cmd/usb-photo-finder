package mover

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// tuner 는 몇 갈래로 나눠 받을 때 가장 빠른지 큰 파일로 재어 보고 고른다.
// PC 와 케이블에 따라 한 갈래가 빠르기도, 두세 갈래가 훨씬 빠르기도 하다.
type tuner struct {
	mu   sync.Mutex
	max  int
	seen [4]struct {
		bytes int64
		sec   float64
		files int
	}
}

const (
	worth   = 24 << 20 // 이보다 큰 파일만 잰다
	samples = 2        // 갈래 수마다 재어 볼 파일 수
)

// pick 은 이 파일을 몇 갈래로 받을지 정한다.
func (t *tuner) pick(size int64) int {
	if size >= worth {
		t.mu.Lock()
		low, at := samples, 0
		for _, n := range []int{2, 1, 3} { // 가장 나을 듯한 것부터 잰다
			if n <= t.max && t.seen[n].files < low {
				low, at = t.seen[n].files, n
			}
		}
		if at > 0 {
			t.seen[at].files++
			t.mu.Unlock()
			return at
		}
		t.mu.Unlock()
	}
	return t.best()
}

func (t *tuner) best() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	at, top := min(2, max(t.max, 1)), 0.0
	for n := 1; n <= min(t.max, 3); n++ {
		if s := t.seen[n]; s.sec > 0 && float64(s.bytes)/s.sec > top*1.03 { // 비슷하면 적은 갈래를 쓴다
			at, top = n, float64(s.bytes)/s.sec
		}
	}
	return at
}

func (t *tuner) add(width int, bytes int64, sec float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.seen[width].bytes += bytes
	t.seen[width].sec += sec
}

func (t *tuner) String() string {
	if t.max < 2 {
		return "한 갈래"
	}
	best := t.best()
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []string
	for n := 1; n <= min(t.max, 3); n++ {
		if s := t.seen[n]; s.sec > 0 {
			out = append(out, fmt.Sprintf("%d갈래 초당 %.1fMB", n, float64(s.bytes)/1e6/s.sec))
		}
	}
	return strings.Join(append(out, fmt.Sprintf("%d갈래로 받음", best)), " · ")
}

// lap 은 파일 하나를 받는 데 걸린 시간을 잰다. 드라이브를 기다린 파일은 빼야 케이블의 빠르기를 안다.
type lap struct {
	t     *task
	from  time.Time
	bytes int64
	disk  int64
}

func (l *lap) note(m *Mover, p piece) {
	now := time.Now()
	if l.t != p.t {
		*l = lap{t: p.t, from: now, disk: m.spent.disk.Load()}
		return
	}
	l.bytes += int64(p.want)
	if p.t.file.Size >= worth && l.bytes+chunk >= p.t.file.Size && l.disk == m.spent.disk.Load() {
		if sec := now.Sub(l.from).Seconds(); sec > 0 {
			m.tune.add(p.t.width, l.bytes, sec)
		}
		l.bytes = 0
	}
}
