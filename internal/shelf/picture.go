package shelf

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"movebox/internal/preview"
)

// Pictures 는 작은 사진을 만들어 이 PC 의 사용자 폴더에 모아 둔다. 드라이브에는 아무것도 적지 않는다.
type Pictures struct {
	dir  string
	line chan struct{} // 한꺼번에 만드는 수
	once sync.Once
}

const (
	most   = 300 << 20 // 모아 둔 것이 이보다 커지면
	enough = 200 << 20 // 오래된 것부터 지워 이만큼 남긴다
)

// NewPictures 는 dir 에 모으는 것을 준비한다.
func NewPictures(dir string) *Pictures {
	return &Pictures{dir: dir, line: make(chan struct{}, max(1, runtime.NumCPU()/2))}
}

// Get 은 파일의 작은 사진(JPEG)이다. 만들 수 없는 종류면 오류를 돌려준다.
func (p *Pictures) Get(full string) ([]byte, error) {
	st, err := os.Stat(full)
	if err != nil {
		return nil, err
	}
	sum := sha1.Sum(fmt.Appendf(nil, "%s|%d|%d", strings.ToLower(full), st.Size(), st.ModTime().UnixNano()))
	id := hex.EncodeToString(sum[:12])
	name := filepath.Join(p.dir, id[:2], id[2:]+".jpg")
	if b, err := os.ReadFile(name); err == nil {
		if len(b) == 0 { // 지난번에 만들지 못한 파일
			return nil, preview.ErrKind
		}
		return b, nil
	}
	p.once.Do(func() { go p.tidy() })
	p.line <- struct{}{}
	defer func() { <-p.line }()
	f, err := os.Open(full)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := preview.Tile(filepath.Base(full), f, st.Size())
	if err != nil {
		b = nil
	}
	if os.MkdirAll(filepath.Dir(name), 0o700) == nil {
		_ = os.WriteFile(name, b, 0o600)
	}
	return b, err
}

func (p *Pictures) tidy() {
	type old struct {
		name string
		size int64
		at   int64
	}
	var all []old
	var sum int64
	_ = filepath.Walk(p.dir, func(name string, i os.FileInfo, err error) error {
		if err == nil && i.Mode().IsRegular() {
			all = append(all, old{name, i.Size(), i.ModTime().Unix()})
			sum += i.Size()
		}
		return nil
	})
	if sum < most {
		return
	}
	slices.SortFunc(all, func(a, b old) int { return int(a.at - b.at) })
	for _, o := range all {
		if sum < enough {
			return
		}
		if os.Remove(o.name) == nil {
			sum -= o.size
		}
	}
}
