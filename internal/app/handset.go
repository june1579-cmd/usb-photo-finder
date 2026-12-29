package app

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"movebox/internal/android"
	"movebox/internal/apple"
	"movebox/internal/erase"
	"movebox/internal/library"
	"movebox/internal/mover"
	"movebox/internal/phone"
	"movebox/internal/preview"
)

// handset 은 화면이 다루는 휴대폰 하나다. 아이폰과 안드로이드가 같은 모양을 갖춘다.
type handset interface {
	mover.Phone
	ID() string  // 지금 꽂혀 있는 자리
	Key() string // 다시 꽂아도 바뀌지 않는 고유 번호
	About() phoneInfo
	Alive() bool
	Space() (total, free int64, how string)
	Read(temp string, progress library.Progress, log func(string, ...any)) (*library.Library, error)
	Picture(it *library.Item, busy bool) ([]byte, string, error)
	Erase(ctx context.Context, all, items []*library.Item, safe func(*library.Item) bool, progress erase.Progress, log func(string, ...any)) (erase.Result, error)
	Refuses(all []*library.Item) bool // 편집한 동영상을 케이블로는 지우지 않는 휴대폰인지
	Ready() error                     // 다시 꽂은 뒤 이어서 옮길 채비를 한다
	Close()
}

// tally 는 작은 사진을 어디서 얻었는지 센다(기록에만 쓴다).
type tally struct{ phone, file, none atomic.Int32 }

// ---------------------------------------------------------------- 아이폰

type iphone struct {
	*apple.Phone
	count  *tally
	learnt atomic.Bool // 편집한 동영상을 지워 보고, 지워지지 않는 것을 알았다
	mu     sync.Mutex
	thumbs *apple.AFC
	tried  time.Time
	noted  sync.Once
	making chan struct{}
	log    func(string, ...any)
}

func openIPhone(d apple.Device, count *tally, log func(string, ...any)) (handset, error) {
	p, err := apple.Open(d)
	if err != nil {
		return nil, err
	}
	return &iphone{Phone: p, count: count, log: log, making: make(chan struct{}, 2)}, nil
}

func (p *iphone) ID() string  { return p.Device.UDID }
func (p *iphone) Key() string { return p.Device.UDID }
func (p *iphone) Alive() bool { return true } // 꽂혀 있는지는 Apple 창구의 목록으로 안다
func (p *iphone) About() phoneInfo {
	return phoneInfo{Kind: phone.IPhone, Name: p.Name, Model: modelName(p.Model), Version: "iOS " + p.Version}
}

// Space 는 아이폰의 저장 공간이다. 아이폰의 설정 화면과 같은 값을 먼저 묻고, 답하지 않으면 파일 창구의 값을 쓴다.
func (p *iphone) Space() (total, free int64, how string) {
	files, err := p.Files(20 * time.Second)
	if err != nil {
		return 0, 0, err.Error()
	}
	defer files.Close()
	raw, rawFree, _ := files.Space()
	total, free, all, err := p.Usage()
	how = "비어 있는 자리 " + size(rawFree)
	for _, k := range slices.Sorted(maps.Keys(all)) {
		if all[k] > 1<<20 {
			how += fmt.Sprintf(" · %s %s", k, size(all[k]))
		}
	}
	if err != nil {
		return raw, rawFree, how + " · " + err.Error()
	}
	return total, max(free, rawFree), how
}

func (p *iphone) Read(temp string, progress library.Progress, log func(string, ...any)) (*library.Library, error) {
	return library.Read(func() (*apple.AFC, error) { return p.Files(60 * time.Second) }, temp, progress, log)
}

func (p *iphone) Ready() error {
	f, err := p.Files(10 * time.Second)
	if err == nil {
		f.Close()
	}
	return err
}

func (p *iphone) Erase(ctx context.Context, all, items []*library.Item, safe func(*library.Item) bool, progress erase.Progress, log func(string, ...any)) (erase.Result, error) {
	r, err := erase.Run(ctx, p.Phone, all, items, safe, p.Refuses(all), progress, log)
	if r.Count(erase.Covered) > 0 {
		p.learnt.Store(true)
	}
	return r, err
}

func (p *iphone) Refuses(all []*library.Item) bool {
	return p.learnt.Load() || erase.Refuses(p.Version, all)
}

func (p *iphone) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.thumbs != nil {
		p.thumbs.Close()
		p.thumbs = nil
	}
}

// window 는 작은 사진을 읽는 창구다. 오래 쉬어 끊겼으면 다시 연다.
func (p *iphone) window() (*apple.AFC, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.thumbs != nil && p.thumbs.Err() == nil {
		return p.thumbs, nil
	}
	if time.Since(p.tried) < 3*time.Second {
		return nil, phone.Fail(phone.Unplugged, nil, "작은 사진 창구")
	}
	p.tried = time.Now()
	f, err := p.Files(20 * time.Second)
	if err == nil {
		p.thumbs = f
		p.tried = time.Time{}
	}
	return f, err
}

// Picture 는 사진 앱이 만들어 둔 작은 사진을 가져온다. 없으면 원본에서 만든다.
func (p *iphone) Picture(it *library.Item, busy bool) ([]byte, string, error) {
	files, err := p.window()
	if err != nil {
		return nil, "", err
	}
	names, err := files.Names(it.ThumbAt)
	if err == nil {
		sort.Slice(names, func(i, j int) bool { return rank(names[i]) < rank(names[j]) })
		for _, n := range names {
			if !strings.EqualFold(path.Ext(n), ".jpg") {
				continue
			}
			var b bytes.Buffer
			if files.ReadFile(it.ThumbAt+"/"+n, 4<<20, &b, nil) == nil && b.Len() > 100 {
				p.count.phone.Add(1)
				return b.Bytes(), "image/jpeg", nil
			}
		}
	}
	p.noted.Do(func() { p.log("사진 앱의 작은 사진이 없음: %s (%v)", it.ThumbAt, err) })
	if busy && it.Video { // 옮기는 동안에는 동영상을 푸는 데 힘을 쓰지 않는다
		return nil, "", preview.ErrKind
	}
	p.making <- struct{}{} // 한꺼번에 둘까지만 만들어 PC 가 버벅이지 않게 한다
	defer func() { <-p.making }()
	f := it.Files[0]
	src, err := files.Open(f.Path)
	if err != nil {
		return nil, "", err
	}
	defer src.Close()
	b, kind, err := preview.Small(f.Path, src, f.Size, busy)
	if err != nil {
		if p.count.none.Add(1) <= 5 {
			p.log("작은 사진을 만들지 못함: %s (%v)", f.Path, err)
		}
		return nil, "", err
	}
	p.count.file.Add(1)
	return b, kind, nil
}

// rank 는 화면에 쓰기 좋은 크기부터 고른다. 5005 는 짧은 쪽이 256점 안팎이다.
func rank(name string) string {
	for i, want := range []string{"5005", "5003", "5002"} {
		if strings.HasPrefix(name, want) {
			return strconv.Itoa(i)
		}
	}
	return "9" + name
}

// ---------------------------------------------------------------- 갤럭시와 다른 안드로이드

type galaxy struct {
	*android.Phone
	count *tally
	log   func(string, ...any)
}

func (p *galaxy) ID() string  { return p.Device.ID }
func (p *galaxy) Alive() bool { return p.Err() == nil }
func (p *galaxy) About() phoneInfo {
	model := p.Model
	if strings.EqualFold(model, p.Name) {
		model = ""
	}
	return phoneInfo{Kind: p.Kind, Name: p.Name, Model: model}
}

func (p *galaxy) Space() (total, free int64, how string) {
	total, free, err := p.Phone.Space()
	if err != nil {
		return 0, 0, err.Error()
	}
	return total, free, "저장 공간의 합"
}

func (p *galaxy) Read(_ string, progress library.Progress, _ func(string, ...any)) (*library.Library, error) {
	return p.Phone.Read(progress)
}

func (p *galaxy) Ready() error { return p.Again() }

func (p *galaxy) Refuses([]*library.Item) bool { return false }

func (p *galaxy) Erase(ctx context.Context, _, items []*library.Item, safe func(*library.Item) bool, progress erase.Progress, log func(string, ...any)) (erase.Result, error) {
	return p.Phone.Erase(ctx, items, safe, progress, log)
}

func (p *galaxy) Picture(it *library.Item, busy bool) ([]byte, string, error) {
	if busy { // 갤럭시는 한 번에 한 가지만 할 수 있다. 옮기는 동안에는 이미 옮긴 파일로 보여 준다
		return nil, "", preview.ErrKind
	}
	b, kind, err := p.Phone.Picture(it)
	if err != nil {
		if p.count.none.Add(1) <= 5 {
			p.log("작은 사진을 만들지 못함: %s (%v)", it.Files[0].Path, err)
		}
		return nil, "", err
	}
	p.count.phone.Add(1)
	return b, kind, nil
}
