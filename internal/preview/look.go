package preview

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"path"
	"strings"

	"github.com/gen2brain/h265/heic"
)

// 아이폰 앱의 서버가 쓰는 것들: 사진의 크기와 동영상의 길이를 알아내고, 앱에 보낼 작은 사진을 만든다.

func guard(err *error) {
	if e := recover(); e != nil {
		*err = fmt.Errorf("풀지 못함: %v", e)
	}
}

// Look 은 보이는 그대로의 가로와 세로, 동영상의 길이(초)를 돌려준다. 앞머리만 읽는다. 모르면 0 이다.
func Look(name string, r io.ReaderAt, size int64) (w, h int, secs float64, err error) {
	defer guard(&err)
	in := &ahead{r: r, size: size}
	turn := 1
	var conf image.Config
	switch strings.ToLower(path.Ext(name)) {
	case ".heic", ".heif", ".hif":
		conf, err = heic.DecodeConfig(io.NewSectionReader(in, 0, size))
	case ".mov", ".mp4", ".m4v":
		return in.movie()
	case ".jpg", ".jpeg":
		head := make([]byte, min(size, exifSize))
		n, _ := in.ReadAt(head, 0)
		_, turn = exif(head[:n])
		conf, err = jpeg.DecodeConfig(io.NewSectionReader(in, 0, size))
	default:
		conf, _, err = image.DecodeConfig(io.NewSectionReader(in, 0, size))
	}
	if err != nil {
		return 0, 0, 0, err
	}
	if turn >= 5 {
		return conf.Height, conf.Width, 0, nil
	}
	return conf.Width, conf.Height, 0, nil
}

func (a *ahead) movie() (w, h int, secs float64, err error) {
	moov, err := a.find("moov")
	if err != nil {
		return 0, 0, 0, err
	}
	if m := child(moov, "mvhd"); len(m) >= 20 {
		scale, length := u32(m, 12), u32(m, 16)
		if m[0] == 1 && len(m) >= 32 {
			scale, length = u32(m, 20), int64(binary.BigEndian.Uint64(m[24:]))
		}
		if scale > 0 {
			secs = float64(length) / float64(scale)
		}
	}
	for _, trak := range children(moov, "trak") {
		t := readTrack(trak)
		k := child(trak, "tkhd")
		if !t.video || len(k) < 84 {
			continue
		}
		w, h = int(u32(k, len(k)-8)>>16), int(u32(k, len(k)-4)>>16)
		if t.turn%2 == 1 {
			w, h = h, w
		}
		return w, h, secs, nil
	}
	return 0, 0, secs, errVideo
}

// Tile 은 목록에 보일 작은 사진이다. 언제나 작은 JPEG 하나다.
func Tile(name string, r io.ReaderAt, size int64) (out []byte, err error) {
	defer guard(&err)
	ext := strings.ToLower(path.Ext(name))
	if shown[ext] == "" {
		return Make(name, r, size)
	}
	img, turn, err := whole(r, size)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err = jpeg.Encode(&b, shrink(img), &jpeg.Options{Quality: 78}); err != nil {
		return nil, err
	}
	return turned(b.Bytes(), turn), nil
}

func whole(r io.ReaderAt, size int64) (image.Image, int, error) {
	if size <= 0 || size > openSize {
		return nil, 1, ErrKind
	}
	b := make([]byte, size)
	if n, err := r.ReadAt(b, 0); int64(n) != size {
		return nil, 1, errors.Join(io.ErrUnexpectedEOF, err)
	}
	conf, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || conf.Width*conf.Height > pixels {
		return nil, 1, errors.Join(ErrKind, err)
	}
	turn := 1
	if b[0] == 0xFF {
		_, turn = exif(b[:min(len(b), exifSize)])
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	return img, turn, err
}

// JPEG 은 HEIC 사진을 어디서나 열리는 JPEG 으로 바꾼다. 크기는 그대로다.
func JPEG(name string, r io.ReaderAt, size int64) (out []byte, err error) {
	defer guard(&err)
	switch strings.ToLower(path.Ext(name)) {
	case ".heic", ".heif", ".hif":
	default:
		return nil, ErrKind
	}
	if size > openSize {
		return nil, ErrKind
	}
	img, err := heic.Decode(io.NewSectionReader(r, 0, size), heic.Options{AutoRotate: true, Threads: 1, FrameSizeLimit: pixels})
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	err = jpeg.Encode(&b, img, &jpeg.Options{Quality: 90})
	return b.Bytes(), err
}
