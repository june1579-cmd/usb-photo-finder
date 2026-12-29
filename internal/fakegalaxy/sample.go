package fakegalaxy

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand"
	"os"
	"path/filepath"
	"time"

	"movebox/internal/fakephone"
)

// Fill 은 root 에 갤럭시 속처럼 폴더와 사진을 만든다. 저장 공간은 내부 저장공간과 SD 카드 둘이다.
func Fill(root string, n, months int) error {
	r := rand.New(rand.NewSource(11))
	in, card := filepath.Join(root, "내부 저장공간"), filepath.Join(root, "SD 카드")
	end := time.Date(2026, 12, 29, 15, 0, 0, 0, time.Local)
	begin := end.AddDate(0, -months+1, 0)
	span := end.Sub(begin)
	for i := range n {
		at := begin.Add(time.Duration(float64(span) * float64(i) / float64(n))).Truncate(time.Second)
		stamp := at.Format("20060102_150405")
		dir, name, size, screen := filepath.Join(in, "DCIM", "Camera"), stamp+".jpg", 900_000+r.Intn(2_500_000), false
		switch k := r.Intn(40); {
		case k < 6:
			name, size = stamp+".mp4", 6_000_000+r.Intn(70_000_000)
		case k < 9:
			dir, name, size, screen = filepath.Join(in, "DCIM", "Screenshots"), "Screenshot_"+stamp+"_KakaoTalk.jpg", 200_000+r.Intn(300_000), true
		case k < 12:
			dir, name, size = filepath.Join(in, "Pictures", "KakaoTalk"), fmt.Sprintf("%d.jpg", at.UnixMilli()), 100_000+r.Intn(400_000)
		case k == 12:
			dir, name = filepath.Join(card, "DCIM", "Camera"), stamp+".jpg"
		case k == 13:
			dir, name = filepath.Join(in, "Download"), fmt.Sprintf("바다_%d.png", i)
		}
		if err := put(filepath.Join(dir, name), i, size, screen, at); err != nil {
			return err
		}
	}
	at := end.Add(-90 * time.Minute)
	for name, size := range map[string]int{ // 목록에 나오면 안 되는 것들
		"DCIM/.thumbnails/1.jpg": 900, "Pictures/.trashed-1767000000-20261201_101010.jpg": 900, "Android/data/com.app/cache/x.jpg": 900, "Music/노래.mp3": 900,
		"Music/cover.jpg": 900, "Download/계약서.pdf": 900, "Pictures/숨긴 폴더/.nomedia": 0, "Pictures/숨긴 폴더/a.jpg": 900, "DCIM/Camera/빈 파일.jpg": 0,
	} {
		p := filepath.Join(in, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, make([]byte, size), 0o644); err != nil {
			return err
		}
		_ = os.Chtimes(p, at, at)
	}
	return nil
}

func put(name string, seed, size int, screen bool, at time.Time) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	var b []byte
	switch filepath.Ext(name) {
	case ".jpg":
		img, turn := fakephone.Scene(seed, screen), 1
		if !screen && img.Bounds().Dx() < img.Bounds().Dy() { // 세워서 찍은 사진은 눕혀 적고 방향을 따로 적는다
			img, turn = lay(img), 6
		}
		b = Photo(img, turn)
	case ".png":
		b = []byte("\x89PNG\r\n\x1a\n")
	}
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	if _, err = f.Write(b); err == nil && size > len(b) {
		if err = f.Truncate(int64(size)); err == nil { // 뒤는 자리만 차지한다. 끝 몇 바이트로 파일마다 다르게 한다
			_, err = f.WriteAt(binary.BigEndian.AppendUint64(nil, uint64(seed)+1), int64(size-8))
		}
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Chtimes(name, at, at)
}

type laid struct{ image.Image }

func lay(img image.Image) image.Image { return laid{img} }

func (l laid) Bounds() image.Rectangle {
	b := l.Image.Bounds()
	return image.Rect(0, 0, b.Dy(), b.Dx())
}

func (l laid) At(x, y int) color.Color {
	return l.Image.At(l.Image.Bounds().Dx()-1-y, x)
}

// Photo 는 휴대폰 카메라처럼 방향과 작은 사진이 적힌 JPEG 를 만든다.
func Photo(img image.Image, turn int) []byte {
	var thumb, body bytes.Buffer
	_ = jpeg.Encode(&thumb, img, &jpeg.Options{Quality: 75})
	_ = jpeg.Encode(&body, img, &jpeg.Options{Quality: 80})
	o := binary.LittleEndian
	t := o.AppendUint32(o.AppendUint16([]byte("II"), 42), 8)
	t = o.AppendUint16(o.AppendUint16(o.AppendUint16(t, 1), 0x0112), 3)
	t = o.AppendUint16(o.AppendUint16(o.AppendUint32(t, 1), uint16(turn)), 0)
	t = o.AppendUint16(o.AppendUint32(t, 26), 2)
	for _, e := range [][2]uint32{{0x0201, 56}, {0x0202, uint32(thumb.Len())}} {
		t = o.AppendUint32(o.AppendUint32(o.AppendUint16(o.AppendUint16(t, uint16(e[0])), 4), 1), e[1])
	}
	t = append(o.AppendUint32(t, 0), thumb.Bytes()...)
	out := binary.BigEndian.AppendUint16([]byte{0xFF, 0xD8, 0xFF, 0xE1}, uint16(len(t)+8))
	out = append(append(out, "Exif\x00\x00"...), t...)
	return append(out, body.Bytes()[2:]...)
}
