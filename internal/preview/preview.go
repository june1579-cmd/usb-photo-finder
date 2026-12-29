// Package preview 는 사진 앱이 만들어 둔 작은 사진을 볼 수 없을 때 쓴다.
// 원본에서 필요한 조각만 읽어 작은 사진을 만든다. 사진(HEIC)은 그 안에 든 작은 사진을, 동영상은 첫 장면을 푼다.
package preview

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"path"
	"strings"
	"sync"

	"github.com/gen2brain/h265/heic"
)

// ErrKind 는 여기서 만들 수 없는 종류라는 뜻이다.
var ErrKind = errors.New("작은 사진을 만들 수 없는 종류")

const (
	side      = 400         // 작은 사진의 긴 쪽
	headSize  = 64 << 10    // 한 번에 받아 두는 앞머리
	wholeSize = 8 << 20     // 작은 사진이 들어 있지 않은 HEIC 를 통째로 풀어 볼 크기
	pixels    = 8192 * 8192 // 이보다 큰 그림이라고 적힌 파일은 풀지 않는다
)

// Make 는 작은 사진(JPEG)을 만든다. r 은 아무 자리나 읽을 수 있어야 하고, 다 읽지 않는다.
func Make(name string, r io.ReaderAt, size int64) (out []byte, err error) {
	defer func() {
		if e := recover(); e != nil { // 이상한 파일 하나 때문에 프로그램이 꺼지지 않게 한다
			out, err = nil, fmt.Errorf("풀지 못함: %v", e)
		}
	}()
	in := &ahead{r: r, size: size}
	var img image.Image
	switch strings.ToLower(path.Ext(name)) {
	case ".heic", ".heif", ".hif":
		img, err = still(in)
	case ".mov", ".mp4", ".m4v":
		img, err = firstFrame(in)
	default:
		err = ErrKind
	}
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err = jpeg.Encode(&b, img, &jpeg.Options{Quality: 82}); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// still 은 HEIC 안에 든 작은 사진을 꺼낸다. 프로그램을 지키려고 한 갈래로만 푼다(다른 갈래에서 나는 오류는 받아 낼 수 없다).
func still(in *ahead) (image.Image, error) {
	o := heic.Options{AutoRotate: true, Threads: 1, FrameSizeLimit: pixels}
	img, err := heic.DecodeThumbnail(io.NewSectionReader(in, 0, in.size), o)
	if errors.Is(err, heic.ErrNoThumbnail) && in.size <= wholeSize {
		img, err = heic.Decode(io.NewSectionReader(in, 0, in.size), o)
	}
	if err != nil {
		return nil, err
	}
	return shrink(img), nil
}

// shrink 는 큰 그림을 줄인다.
func shrink(img image.Image) image.Image {
	b := img.Bounds()
	w, h := fit(b.Dx(), b.Dy())
	if w == b.Dx() && h == b.Dy() {
		return img
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0, y1 := y*b.Dy()/h, (y+1)*b.Dy()/h
		for x := range w {
			x0, x1 := x*b.Dx()/w, (x+1)*b.Dx()/w
			var r, g, bl, n uint64
			for sy := y0; sy < y1; sy += 2 {
				for sx := x0; sx < x1; sx += 2 {
					cr, cg, cb, _ := img.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
					r, g, bl, n = r+uint64(cr), g+uint64(cg), bl+uint64(cb), n+1
				}
			}
			i := out.PixOffset(x, y)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = byte(r/n>>8), byte(g/n>>8), byte(bl/n>>8), 255
		}
	}
	return out
}

func fit(w, h int) (int, int) {
	if long := max(w, h); long > side {
		return max(1, w*side/long), max(1, h*side/long)
	}
	return w, h
}

// ahead 는 앞머리를 한 번에 받아 두어, 몇 바이트씩 묻느라 케이블을 여러 번 오가지 않게 한다.
type ahead struct {
	r    io.ReaderAt
	size int64
	once sync.Once
	head []byte
}

func (a *ahead) ReadAt(p []byte, off int64) (int, error) {
	if off < headSize {
		a.once.Do(func() {
			b := make([]byte, min(headSize, a.size))
			if n, _ := a.r.ReadAt(b, 0); n == len(b) {
				a.head = b
			}
		})
		if off+int64(len(p)) <= int64(len(a.head)) {
			return copy(p, a.head[off:]), nil
		}
	}
	return a.r.ReadAt(p, off)
}
