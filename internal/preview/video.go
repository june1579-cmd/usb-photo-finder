package preview

import (
	"encoding/binary"
	"errors"
	"image"

	"github.com/gen2brain/h264/avc"
	"github.com/gen2brain/h265/hevc"
)

var errVideo = errors.New("동영상의 첫 장면을 찾지 못함")

// track 은 동영상에서 첫 장면을 푸는 데 필요한 것이다.
type track struct {
	video bool
	kind  string // hvcC 또는 avcC
	setup []byte
	at    int64 // 첫 장면의 자리
	size  int64
	turn  int // 시계 방향으로 90도씩 몇 번 돌려 보는지
}

// firstFrame 은 동영상의 첫 장면을 푼다.
func firstFrame(in *ahead) (image.Image, error) {
	moov, err := in.find("moov")
	if err != nil {
		return nil, err
	}
	for _, trak := range children(moov, "trak") {
		t := readTrack(trak)
		if !t.video || t.setup == nil || t.at <= 0 || t.size <= 0 || t.size > 32<<20 {
			continue
		}
		data := make([]byte, t.size)
		if _, err := in.ReadAt(data, t.at); err != nil {
			return nil, err
		}
		p, err := t.decode(data)
		if err != nil {
			return nil, err
		}
		return p.picture(t.turn), nil
	}
	return nil, errVideo
}

// find 는 파일의 맨 바깥 상자 하나를 찾아 읽는다. 아이폰은 이 상자를 파일 끝에 둔다.
func (a *ahead) find(name string) ([]byte, error) {
	for at := int64(0); at+8 <= a.size; {
		var h [16]byte
		n := min(int64(len(h)), a.size-at)
		if _, err := a.ReadAt(h[:n], at); err != nil {
			return nil, err
		}
		size, head := int64(binary.BigEndian.Uint32(h[:])), int64(8)
		if size == 1 && n == 16 {
			size, head = int64(binary.BigEndian.Uint64(h[8:])), 16
		} else if size == 0 {
			size = a.size - at
		}
		if size < head || size > a.size-at {
			return nil, errVideo
		}
		if string(h[4:8]) == name {
			if size > 32<<20 {
				return nil, errVideo
			}
			b := make([]byte, size-head)
			_, err := a.ReadAt(b, at+head)
			return b, err
		}
		at += size
	}
	return nil, errVideo
}

// children 은 상자 안에서 이름이 같은 상자들의 속을 돌려준다.
func children(b []byte, name string) (out [][]byte) {
	for len(b) >= 8 {
		size := int(binary.BigEndian.Uint32(b))
		if size < 8 || size > len(b) {
			return
		}
		if string(b[4:8]) == name {
			out = append(out, b[8:size])
		}
		b = b[size:]
	}
	return
}

func child(b []byte, names ...string) []byte {
	for _, n := range names {
		all := children(b, n)
		if len(all) == 0 {
			return nil
		}
		b = all[0]
	}
	return b
}

func u32(b []byte, at int) int64 {
	if at < 0 || at+4 > len(b) {
		return 0
	}
	return int64(binary.BigEndian.Uint32(b[at:]))
}

func readTrack(trak []byte) (t track) {
	if h := child(trak, "mdia", "hdlr"); len(h) >= 12 {
		t.video = string(h[8:12]) == "vide"
	}
	if h := child(trak, "tkhd"); len(h) > 0 { // 세워 찍은 동영상은 돌려 보라고 적혀 있다
		at := 40
		if h[0] == 1 {
			at = 52
		}
		a, b := int32(u32(h, at)), int32(u32(h, at+4))
		switch {
		case b > 0 && a == 0:
			t.turn = 1
		case a < 0:
			t.turn = 2
		case b < 0 && a == 0:
			t.turn = 3
		}
	}
	table := child(trak, "mdia", "minf", "stbl")
	if s := child(table, "stsd"); len(s) > 8+86 {
		entry := s[8:]
		if n := u32(entry, 0); n > 86 && n <= int64(len(entry)) {
			for _, kind := range []string{"hvcC", "avcC"} {
				if c := child(entry[86:n], kind); c != nil {
					t.kind, t.setup = kind, c
				}
			}
		}
	}
	if s := child(table, "stsz"); len(s) >= 12 {
		if t.size = u32(s, 4); t.size == 0 {
			t.size = u32(s, 12)
		}
	}
	if s := child(table, "stco"); s != nil {
		t.at = u32(s, 8)
	} else if s := child(table, "co64"); len(s) >= 16 {
		t.at = int64(binary.BigEndian.Uint64(s[8:]))
	}
	return
}

func (t track) decode(data []byte) (*planes, error) {
	if t.kind == "avcC" {
		c, err := avc.ParseConfig(t.setup)
		if err != nil {
			return nil, err
		}
		d := avc.Decoder{Threads: 1, SizeLimit: pixels}
		var got []*avc.Picture
		units := avc.SplitAVCC(data, c.LengthSize)
		for _, set := range [][][]byte{c.PPS, c.SPS} {
			for _, b := range set {
				if u, ok := avc.ParseNAL(b); ok {
					units = append([]avc.NALUnit{u}, units...)
				}
			}
		}
		for _, u := range units {
			p, err := d.DecodeNAL(u)
			if err != nil {
				return nil, err
			}
			got = append(got, p...)
		}
		if got = append(got, d.Flush()...); len(got) == 0 {
			return nil, errVideo
		}
		p := got[0]
		return &planes{w: p.CropW, h: p.CropH, x: p.CropX, y: p.CropY, luma: p.StrideY, chroma: p.StrideC, format: p.ChromaFormat, bits: p.BitDepth,
			a: [3][]uint8{p.Y, p.Cb, p.Cr}, b: [3][]uint16{p.Y16, p.Cb16, p.Cr16}}, nil
	}
	c, err := hevc.ParseConfig(t.setup)
	if err != nil {
		return nil, err
	}
	var d hevc.Decoder
	d.Threads(1)
	d.FrameThreads(1)
	d.FrameSizeLimit(pixels)
	var units []hevc.NALUnit
	for _, b := range c.NALUnits {
		if u, ok := hevc.ParseNAL(b); ok {
			units = append(units, u)
		}
	}
	var got []*hevc.Picture
	for _, u := range append(units, hevc.SplitHVCC(data, c.LengthSize)...) {
		p, err := d.DecodeNAL(u)
		if err != nil {
			return nil, err
		}
		got = append(got, p...)
	}
	if got = append(got, d.Flush()...); len(got) == 0 {
		return nil, errVideo
	}
	p := got[0]
	return &planes{w: p.CropW, h: p.CropH, x: p.CropX, y: p.CropY, luma: p.StrideY, chroma: p.StrideC, format: p.ChromaFormat, bits: p.BitDepth,
		full: p.FullRange, hdr: p.ColorTransfer == 18, wide: p.ColorMatrix == 9,
		a: [3][]uint8{p.Y, p.Cb, p.Cr}, b: [3][]uint16{p.Y16, p.Cb16, p.Cr16}}, nil
}

// planes 는 풀어낸 장면의 밝기와 색이다. 8비트면 a, 그보다 깊으면 b 에 있다.
type planes struct {
	w, h, x, y      int
	luma, chroma    int
	format, bits    int
	full, hdr, wide bool
	a               [3][]uint8
	b               [3][]uint16
}

// mean 은 네모 안의 평균값을 0~1 로 돌려준다.
func (p *planes) mean(plane, stride, x0, y0, x1, y1 int) float32 {
	x1, y1 = max(x1, x0+1), max(y1, y0+1)
	var sum, n int
	for y := y0; y < y1; y += 2 {
		for x := x0; x < x1; x += 2 {
			if at := y*stride + x; p.b[plane] != nil {
				sum += int(p.b[plane][at])
			} else {
				sum += int(p.a[plane][at])
			}
			n++
		}
	}
	return float32(sum) / float32(n) / float32(int(1)<<p.bits)
}

// picture 는 줄이고 돌려서 화면에 보일 그림으로 바꾼다.
func (p *planes) picture(turn int) image.Image {
	w, h := fit(p.w, p.h)
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	if turn%2 == 1 {
		out = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	sx, sy := 1, 1 // 색은 가로세로 절반으로 적힌 것이 보통이다
	if p.format == 1 || p.format == 2 {
		sx = 2
	}
	if p.format == 1 {
		sy = 2
	}
	red, blue := float32(1.5748), float32(1.8556) // BT.709
	if p.wide {
		red, blue = 1.4746, 1.8814 // BT.2020
	}
	kr, kb := 1-red/2, 1-blue/2
	gain := float32(1)
	if p.hdr { // HDR 은 흰색을 4분의 3 높이에 적으므로 그만큼 밝힌다
		gain = 1.2
	}
	level := func(v float32) byte { return byte(max(0, min(255, v*gain*255+.5))) }
	for y := range h {
		y0, y1 := p.y+y*p.h/h, p.y+(y+1)*p.h/h
		for x := range w {
			x0, x1 := p.x+x*p.w/w, p.x+(x+1)*p.w/w
			l, u, v := p.mean(0, p.luma, x0, y0, x1, y1), float32(.5), float32(.5)
			if p.format != 0 {
				u = p.mean(1, p.chroma, x0/sx, y0/sy, x1/sx, y1/sy)
				v = p.mean(2, p.chroma, x0/sx, y0/sy, x1/sx, y1/sy)
			}
			u, v = u-.5, v-.5
			if !p.full {
				l, u, v = (l-16./256)*256/219, u*256/224, v*256/224
			}
			r, b := l+red*v, l+blue*u
			g := (l - kr*r - kb*b) / (1 - kr - kb)
			tx, ty := x, y
			switch turn {
			case 1:
				tx, ty = h-1-y, x
			case 2:
				tx, ty = w-1-x, h-1-y
			case 3:
				tx, ty = y, w-1-x
			}
			i := out.PixOffset(tx, ty)
			out.Pix[i], out.Pix[i+1], out.Pix[i+2], out.Pix[i+3] = level(r), level(g), level(b), 255
		}
	}
	return out
}
