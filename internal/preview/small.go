package preview

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"path"
	"strings"
)

const (
	exifSize = 128 << 10 // JPEG 의 앞머리. 찍은 방향과 작은 사진이 여기에 있다
	showSize = 3 << 20   // 이보다 작은 파일은 그대로 보여 준다
	openSize = 40 << 20  // 통째로 풀어 볼 가장 큰 파일
)

// 화면이 그대로 그릴 수 있는 형식
var shown = map[string]string{".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png", ".gif": "image/gif", ".webp": "image/webp", ".bmp": "image/bmp"}

// Small 은 화면에 바로 쓸 수 있는 작은 사진과 그 형식이다. 속에 든 작은 사진, 작은 파일이면 그대로, 풀어서 줄인 것 순서로 찾는다.
// quick 이면 큰 파일을 통째로 읽지 않는다(옮기는 동안).
func Small(name string, r io.ReaderAt, size int64, quick bool) ([]byte, string, error) {
	ext := strings.ToLower(path.Ext(name))
	kind := shown[ext]
	if kind == "" {
		b, err := Make(name, r, size)
		return b, "image/jpeg", err
	}
	turn := 1
	if kind == "image/jpeg" {
		head := make([]byte, min(size, exifSize))
		n, err := r.ReadAt(head, 0)
		if n == 0 && err != nil {
			return nil, "", err
		}
		thumb, way := exif(head[:n])
		if turn = way; thumb != nil {
			return turned(thumb, turn), kind, nil
		}
	}
	limit := int64(openSize)
	if quick {
		limit = showSize
	}
	if size == 0 || size > limit {
		return nil, "", ErrKind
	}
	b := make([]byte, size)
	if n, err := r.ReadAt(b, 0); int64(n) != size {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return nil, "", err
	}
	if size <= showSize {
		return b, kind, nil
	}
	conf, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || conf.Width*conf.Height > pixels {
		return nil, "", errors.Join(ErrKind, err)
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, "", err
	}
	var out bytes.Buffer
	if err = jpeg.Encode(&out, shrink(img), &jpeg.Options{Quality: 82}); err != nil {
		return nil, "", err
	}
	return turned(out.Bytes(), turn), "image/jpeg", nil
}

// turned 는 작은 사진에 찍은 방향을 적어 준다. 화면이 이것을 보고 바로 세운다.
func turned(b []byte, turn int) []byte {
	if turn < 2 || turn > 8 || len(b) < 2 {
		return b
	}
	mark := []byte{0xFF, 0xD8, 0xFF, 0xE1, 0, 34, 'E', 'x', 'i', 'f', 0, 0, 'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 0x01, 3, 0, 1, 0, 0, 0, byte(turn), 0, 0, 0, 0, 0, 0, 0}
	return append(mark, b[2:]...)
}

// exif 는 JPEG 앞머리에서 작은 사진과 찍은 방향(1~8)을 꺼낸다.
func exif(b []byte) (thumb []byte, turn int) {
	turn = 1
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return nil, turn
	}
	for i := 2; i+4 <= len(b) && b[i] == 0xFF; {
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if b[i+1] == 0xE1 && i+2+n <= len(b) && n > 8 && bytes.HasPrefix(b[i+4:], []byte("Exif\x00\x00")) {
			return tiff(b[i+10 : i+2+n])
		}
		if b[i+1] == 0xDA || n < 2 {
			break
		}
		i += 2 + n
	}
	return nil, turn
}

func tiff(t []byte) (thumb []byte, turn int) {
	turn = 1
	if len(t) < 8 {
		return nil, turn
	}
	var o binary.ByteOrder = binary.LittleEndian
	if t[0] == 'M' {
		o = binary.BigEndian
	}
	at := int(o.Uint32(t[4:]))
	for table := 0; table < 2; table++ { // 첫 표에 방향이, 두 번째 표에 작은 사진이 있다
		if at <= 0 || at+2 > len(t) {
			return nil, turn
		}
		n := int(o.Uint16(t[at:]))
		if at+2+n*12+4 > len(t) {
			return nil, turn
		}
		var off, size int
		for i := 0; i < n; i++ {
			e := t[at+2+i*12:]
			switch tag := o.Uint16(e); {
			case table == 0 && tag == 0x0112:
				if v := int(o.Uint16(e[8:])); v >= 1 && v <= 8 {
					turn = v
				}
			case table == 1 && tag == 0x0201:
				off = int(o.Uint32(e[8:]))
			case table == 1 && tag == 0x0202:
				size = int(o.Uint32(e[8:]))
			}
		}
		if table == 1 && off > 0 && size > 100 && off+size <= len(t) && t[off] == 0xFF && t[off+1] == 0xD8 {
			return t[off : off+size], turn
		}
		at = int(o.Uint32(t[at+2+n*12:]))
	}
	return nil, turn
}
