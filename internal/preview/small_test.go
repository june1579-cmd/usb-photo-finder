package preview

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func picture(w, h int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{byte(x * 7), byte(y * 3), byte(x ^ y), 255})
		}
	}
	return img
}

type both interface {
	binary.ByteOrder
	binary.AppendByteOrder
}

// withExif 는 방향과 작은 사진이 적힌 JPEG 를 만든다.
func withExif(order both, mark string, turn int, thumb, body []byte) []byte {
	var t []byte
	t = append(t, mark...)
	t = order.AppendUint16(t, 42)
	t = order.AppendUint32(t, 8)
	t = order.AppendUint16(t, 1)
	t = order.AppendUint16(order.AppendUint16(t, 0x0112), 3)
	t = order.AppendUint32(t, 1)
	t = order.AppendUint16(order.AppendUint16(t, uint16(turn)), 0)
	t = order.AppendUint32(t, 26) // 다음 표
	t = order.AppendUint16(t, 2)
	for _, e := range [][2]uint32{{0x0201, 56}, {0x0202, uint32(len(thumb))}} {
		t = order.AppendUint16(order.AppendUint16(t, uint16(e[0])), 4)
		t = order.AppendUint32(order.AppendUint32(t, 1), e[1])
	}
	t = order.AppendUint32(t, 0)
	t = append(t, thumb...)
	out := []byte{0xFF, 0xD8, 0xFF, 0xE1}
	out = binary.BigEndian.AppendUint16(out, uint16(len(t)+8))
	out = append(append(out, "Exif\x00\x00"...), t...)
	return append(out, body[2:]...)
}

func TestSmall(t *testing.T) {
	enc := func(img image.Image) []byte {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, img, nil); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	thumb, body := enc(picture(160, 120)), enc(picture(900, 700))
	for _, turn := range []int{1, 3, 6, 8} {
		for mark, order := range map[string]both{"II": binary.LittleEndian, "MM": binary.BigEndian} {
			file := withExif(order, mark, turn, thumb, body)
			got, kind, err := Small("20261229_113000.jpg", bytes.NewReader(file), int64(len(file)), false)
			if err != nil || kind != "image/jpeg" {
				t.Fatal(err, kind)
			}
			conf, _, err := image.DecodeConfig(bytes.NewReader(got))
			if err != nil || conf.Width != 160 {
				t.Fatal("작은 사진이 아님", err, conf)
			}
			if _, way := exif(got); way != turn {
				t.Errorf("%s 방향 %d → %d", mark, turn, way)
			}
		}
	}
	if got, _, err := Small("a.JPG", bytes.NewReader(body), int64(len(body)), false); err != nil || !bytes.Equal(got, body) { // 작은 파일은 그대로
		t.Error(err)
	}
	var big bytes.Buffer
	noise := image.NewRGBA(image.Rect(0, 0, 1400, 1400))
	seed := uint32(1)
	for i := range noise.Pix {
		seed = seed*1664525 + 1013904223
		noise.Pix[i] = byte(seed >> 24)
	}
	_ = png.Encode(&big, noise)
	if big.Len() <= showSize {
		t.Fatal("시험 그림이 작음", big.Len())
	}
	got, kind, err := Small("shot.png", bytes.NewReader(big.Bytes()), int64(big.Len()), false)
	if conf, _, e := image.DecodeConfig(bytes.NewReader(got)); err != nil || e != nil || kind != "image/jpeg" || conf.Width != side {
		t.Error("큰 그림을 줄이지 못함", err, e, conf)
	}
	if _, _, err = Small("shot.png", bytes.NewReader(big.Bytes()), int64(big.Len()), true); err == nil {
		t.Error("옮기는 중에 큰 파일을 통째로 읽음")
	}
	for _, bad := range [][]byte{nil, {0xFF}, {0xFF, 0xD8, 0xFF, 0xE1, 0, 0}, []byte("아무것도 아님"), withExif(binary.LittleEndian, "II", 6, thumb, body)[:60]} {
		_, _, _ = Small("x.jpg", bytes.NewReader(bad), int64(len(bad)), false)
	}
}
