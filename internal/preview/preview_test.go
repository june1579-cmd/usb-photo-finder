package preview

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gen2brain/h265/heic"
	"github.com/gen2brain/h265/hevc"
)

// 왼쪽 위 네모만 빨간 파란 그림. 돌아간 방향까지 알아볼 수 있다.
func sample(w, h int) *image.YCbCr {
	img := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	for y := range h {
		for x := range w {
			c := color.RGBA{20, 60, 220, 255}
			if x < w/2 && y < h/2 {
				c = color.RGBA{230, 30, 20, 255}
			}
			l, u, v := color.RGBToYCbCr(c.R, c.G, c.B)
			img.Y[img.YOffset(x, y)] = l
			img.Cb[img.COffset(x, y)], img.Cr[img.COffset(x, y)] = u, v
		}
	}
	return img
}

func red(img image.Image, x, y int) bool {
	b := img.Bounds()
	r, _, bl, _ := img.At(b.Dx()*x/4, b.Dy()*y/4).RGBA()
	return r > bl
}

func make1(t *testing.T, name string, data []byte) image.Image {
	t.Helper()
	b, err := Make(name, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(name, err)
	}
	img, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(name, err)
	}
	return img
}

func TestStill(t *testing.T) {
	var b bytes.Buffer
	if err := heic.Encode(&b, sample(960, 640)); err != nil {
		t.Fatal(err)
	}
	img := make1(t, "IMG_0001.HEIC", b.Bytes())
	if img.Bounds().Dx() != side || !red(img, 1, 1) || red(img, 3, 3) || red(img, 3, 1) {
		t.Fatal(img.Bounds(), red(img, 1, 1), red(img, 3, 3))
	}
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/gen2brain/h265").Output()
	if err != nil {
		t.Skip(err)
	}
	inside, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(dir)), "heic", "testdata", "thumb.heic")) // 작은 사진이 든 파일
	if err != nil {
		t.Skip(err)
	}
	make1(t, "a.heic", inside)
}

func TestBroken(t *testing.T) {
	var b bytes.Buffer
	if err := heic.Encode(&b, sample(320, 240)); err != nil {
		t.Fatal(err)
	}
	movie := mov(t, sample(320, 240), 0)
	for cut := 0; cut < 40; cut++ {
		for name, whole := range map[string][]byte{"a.heic": b.Bytes(), "a.mov": movie} {
			part := bytes.Clone(whole[:len(whole)*cut/40])
			_, _ = Make(name, bytes.NewReader(part), int64(len(part)))
			bad := bytes.Clone(whole)
			for i := cut * 7; i < len(bad); i += 97 {
				bad[i] ^= byte(cut + 1)
			}
			_, _ = Make(name, bytes.NewReader(bad), int64(len(bad)))
		}
	}
	if _, err := Make("a.dng", bytes.NewReader(nil), 0); err != ErrKind {
		t.Fatal(err)
	}
}

func TestVideo(t *testing.T) {
	where := [][2]int{{1, 1}, {3, 1}, {3, 3}, {1, 3}} // 돌린 뒤 빨간 네모가 있을 자리
	for turn, at := range where {
		img := make1(t, "IMG_0002.MOV", mov(t, sample(640, 480), turn))
		if (img.Bounds().Dx() > img.Bounds().Dy()) != (turn%2 == 0) {
			t.Fatal(turn, img.Bounds())
		}
		for _, p := range where {
			if red(img, p[0], p[1]) != (p == at) {
				t.Fatalf("%d번 돌림: %v 자리가 다름", turn, p)
			}
		}
	}
}

func box(name string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(body)+8)), name...), body...)
}

func be(ns ...uint32) (b []byte) {
	for _, n := range ns {
		b = binary.BigEndian.AppendUint32(b, n)
	}
	return
}

// mov 는 아이폰처럼 mdat 가 앞에, moov 가 끝에 있는 동영상을 만든다.
func mov(t *testing.T, img *image.YCbCr, turn int) []byte {
	t.Helper()
	w, h := img.Rect.Dx(), img.Rect.Dy()
	enc, err := hevc.NewEncoder(hevc.EncoderOptions{Width: w, Height: h, QP: 26})
	if err != nil {
		t.Fatal(err)
	}
	units, err := enc.Encode(hevc.Frame{Y: img.Y, Cb: img.Cb, Cr: img.Cr, StrideY: img.YStride, StrideC: img.CStride})
	if err != nil {
		t.Fatal(err)
	}
	var data []byte
	setup := make([]byte, 23)
	setup[0], setup[16], setup[17], setup[18], setup[21] = 1, 0xFD, 0xF8, 0xF8, 0x0F
	for _, u := range units {
		b := hevc.MarshalNAL(u)
		if kind := b[0] >> 1 & 63; kind >= 32 && kind <= 34 {
			setup[22]++
			setup = append(setup, kind, 0, 1, byte(len(b)>>8), byte(len(b)))
			setup = append(setup, b...)
			continue
		}
		data = append(append(data, be(uint32(len(b)))...), b...)
	}
	matrix := [][4]int32{{1, 0, 0, 1}, {0, 1, -1, 0}, {-1, 0, 0, -1}, {0, -1, 1, 0}}[turn]
	one := func(n int32) uint32 { return uint32(n * 65536) }
	head := box("ftyp", []byte("qt  \x00\x00\x00\x00qt  "))
	at := uint32(len(head) + 16)
	mdat := append(append(be(1), "mdat"...), binary.BigEndian.AppendUint64(nil, uint64(len(data)+16))...) // 큰 동영상처럼 64비트로 적는다
	entry := make([]byte, 78)
	binary.BigEndian.PutUint16(entry[24:], uint16(w))
	binary.BigEndian.PutUint16(entry[26:], uint16(h))
	sound := box("trak", box("mdia", box("hdlr", be(0), []byte("mhlrsoun"), make([]byte, 12))))
	video := box("trak",
		box("tkhd", be(0, 0, 0, 1, 0, 0, 0, 0, 0, 0, one(matrix[0]), one(matrix[1]), 0, one(matrix[2]), one(matrix[3]), 0, 0, 0, 1<<30, uint32(w)<<16, uint32(h)<<16)),
		box("mdia", box("hdlr", be(0), []byte("mhlrvide"), make([]byte, 12)), box("minf", box("stbl",
			box("stsd", be(0, 1), box("hvc1", entry, box("hvcC", setup))),
			box("stsz", be(0, 0, 1, uint32(len(data)))), box("stco", be(0, 1, at))))))
	return bytes.Join([][]byte{head, mdat, data, box("moov", sound, video)}, nil)
}
