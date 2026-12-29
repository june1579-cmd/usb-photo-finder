package fakegalaxy

import (
	"bufio"
	"encoding/binary"
	"io"
	"log"
	"net"
	"os"
	"sync"
)

// 가상 휴대폰을 QEMU 에 꽂는다. QEMU 의 usb-redir 이 쓰는 규격(usbredirproto.h 0.7)을 따르고, 생김새는 안드로이드의 MTP 장치와 같다.
//
//	qemu … -chardev socket,id=g,host=127.0.0.1,port=4000 -device usb-redir,chardev=g

const (
	pkHello       = 0
	pkConnect     = 1
	pkReset       = 3
	pkInterfaces  = 4
	pkEndpoints   = 5
	pkSetConfig   = 6
	pkGetConfig   = 7
	pkConfig      = 8
	pkSetAlt      = 9
	pkGetAlt      = 10
	pkAlt         = 11
	pkStartIntr   = 15
	pkStopIntr    = 16
	pkIntr        = 17
	pkCancel      = 21
	pkControl     = 100
	pkBulk        = 101
	pkIntrData    = 103
	statusOK      = 0
	statusCancel  = 1
	statusStall   = 4
	epIn          = 0x81
	epOut         = 0x02
	epEvent       = 0x83
	packetSize    = 512
	vendorRequest = 1
)

func text(s string) []byte {
	b := []byte{0, 3}
	for _, r := range s {
		b = append(b, byte(r), byte(r>>8))
	}
	b[0] = byte(len(b))
	return b
}

var (
	device = []byte{18, 1, 0x00, 0x02, 0, 0, 0, 64, 0xE8, 0x04, 0x60, 0x68, 0x00, 0x04, 1, 2, 3, 1}
	config = []byte{9, 2, 39, 0, 1, 1, 0, 0xC0, 48,
		9, 4, 0, 0, 3, 0xFF, 0xFF, 0, 4,
		7, 5, epIn, 2, 0x00, 0x02, 0,
		7, 5, epOut, 2, 0x00, 0x02, 0,
		7, 5, epEvent, 3, 28, 0, 6}
	qualifier = []byte{10, 6, 0x00, 0x02, 0, 0, 0, 64, 1, 0}
	names     = map[byte][]byte{0: {4, 3, 0x09, 0x04}, 1: text("SAMSUNG"), 2: text("SAMSUNG_Android"), 3: text("R3CX90FAKE"), 4: text("MTP"),
		0xEE: append([]byte{18}, append(text("MSFT100")[1:], vendorRequest, 0)...)}
	compatible = append([]byte{40, 0, 0, 0, 0, 1, 4, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 1, 'M', 'T', 'P', 0, 0, 0, 0, 0}, make([]byte, 14)...)
)

type wire struct {
	g    *Galaxy
	lock sync.Mutex // 보내기
	c    net.Conn
	w    *bufio.Writer
	wide bool     // 요청 번호를 64비트로 주고받는다(USB 3 자리에 꽂으려면 있어야 한다)
	want []uint64 // 답을 기다리는 읽기 요청(번호, 크기)
	size []int
	out  []*transfer
	cmd  []byte
	Log  func(string, ...any)
}

// transfer 는 휴대폰이 보낼 것 하나다. 끝이 512의 배수면 빈 꾸러미로 끝을 알린다.
type transfer struct {
	head []byte
	f    *os.File
	left int64
	end  bool // 빈 꾸러미를 보내야 함
}

// Serve 는 QEMU 가 연결해 오기를 기다린다. 케이블을 빼 둔 동안에는 받아 주지 않는다.
func (g *Galaxy) Serve(l net.Listener) error {
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		g.mu.Lock()
		in := g.Plugged
		w := &wire{g: g, c: c, w: bufio.NewWriterSize(c, 1<<20), Log: log.Printf}
		if in {
			g.wire = w
		}
		g.mu.Unlock()
		if in {
			log.Printf("QEMU 연결: %v", w.run())
		}
		c.Close()
	}
}

// Cable 은 가상 USB 케이블을 빼거나 꽂는다. 다시 꽂으면 안드로이드처럼 파일 번호가 바뀐다.
func (g *Galaxy) Cable(in bool) {
	g.mu.Lock()
	same := g.Plugged == in
	g.mu.Unlock()
	if same {
		return
	}
	if in {
		_ = g.Scan()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.Plugged = in
	if !in && g.wire != nil {
		g.wire.c.Close()
		g.wire = nil
	}
}

// Permit 은 휴대폰의 '허용'을 누른다. 저장 공간이 생겼다고 컴퓨터에 알린다.
func (g *Galaxy) Permit(yes bool) {
	g.mu.Lock()
	g.Allowed = yes
	w := g.wire
	var ids []uint32
	for i := range g.stores {
		ids = append(ids, storeID(i))
	}
	g.mu.Unlock()
	if w == nil || !yes {
		return
	}
	for _, id := range ids {
		e := binary.LittleEndian.AppendUint32(nil, 16)
		e = binary.LittleEndian.AppendUint16(e, 4)      // 사건
		e = binary.LittleEndian.AppendUint16(e, 0x4004) // 저장 공간이 생김
		e = binary.LittleEndian.AppendUint32(e, 0)
		e = binary.LittleEndian.AppendUint32(e, id)
		w.send(pkIntrData, 0, []byte{epEvent, statusOK, 16, 0}, e)
	}
	w.lock.Lock()
	_ = w.w.Flush()
	w.lock.Unlock()
}

func (w *wire) send(kind uint32, id uint64, head, data []byte) {
	h := binary.LittleEndian.AppendUint32(nil, kind)
	h = binary.LittleEndian.AppendUint32(h, uint32(len(head)+len(data)))
	if w.wide {
		h = binary.LittleEndian.AppendUint64(h, id)
	} else {
		h = binary.LittleEndian.AppendUint32(h, uint32(id))
	}
	w.lock.Lock()
	defer w.lock.Unlock()
	_, _ = w.w.Write(h)
	_, _ = w.w.Write(head)
	_, _ = w.w.Write(data)
}

func (w *wire) run() error {
	hello := make([]byte, 64)
	copy(hello, "movebox fake galaxy")
	const caps = 1<<1 | 1<<4 | 1<<5 | 1<<6 // 버전, 꾸러미 크기, 64비트 번호, 32비트 길이
	w.send(pkHello, 0, binary.LittleEndian.AppendUint32(hello, caps), nil)
	if err := w.w.Flush(); err != nil {
		return err
	}
	r := bufio.NewReaderSize(w.c, 1<<20)
	for {
		h := make([]byte, 16)[:12]
		if w.wide {
			h = h[:16]
		}
		if _, err := io.ReadFull(r, h); err != nil {
			return err
		}
		kind, size, id := binary.LittleEndian.Uint32(h), binary.LittleEndian.Uint32(h[4:]), binary.LittleEndian.Uint64(h[8:16])
		if size > 64<<20 {
			return io.ErrShortBuffer
		}
		b := make([]byte, size)
		if _, err := io.ReadFull(r, b); err != nil {
			return err
		}
		w.handle(kind, id, b)
		if r.Buffered() == 0 {
			w.lock.Lock()
			err := w.w.Flush()
			w.lock.Unlock()
			if err != nil {
				return err
			}
		}
	}
}

func (w *wire) handle(kind uint32, id uint64, b []byte) {
	switch kind {
	case pkHello:
		w.wide = len(b) >= 68 && b[64]&(1<<5) != 0
		in := binary.LittleEndian.AppendUint32(nil, 1)
		in = append(in, make([]byte, 32)...)
		for _, v := range []byte{0xFF, 0xFF, 0} {
			in = append(append(in, v), make([]byte, 31)...)
		}
		w.send(pkInterfaces, 0, in, nil)
		types, every, where, packets := make([]byte, 32), make([]byte, 32), make([]byte, 32), make([]byte, 64)
		for i := range types {
			types[i] = 255
		}
		types[0], types[16] = 0, 0
		put := func(ep, kind, interval byte, size uint16) {
			i := int(ep&0x80)>>3 | int(ep&0x0F)
			types[i], every[i] = kind, interval
			binary.LittleEndian.PutUint16(packets[i*2:], size)
		}
		binary.LittleEndian.PutUint16(packets[0:], 64)
		binary.LittleEndian.PutUint16(packets[32:], 64)
		put(epIn, 2, 0, packetSize)
		put(epOut, 2, 0, packetSize)
		put(epEvent, 3, 6, 28)
		w.send(pkEndpoints, 0, append(append(append(types, every...), where...), packets...), nil)
		w.send(pkConnect, 0, []byte{2, 0, 0, 0, 0xE8, 0x04, 0x60, 0x68, 0x00, 0x04}, nil)
	case pkReset:
		w.want, w.size, w.out, w.cmd = nil, nil, nil, nil
	case pkSetConfig:
		w.send(pkConfig, id, []byte{statusOK, b[0]}, nil)
	case pkGetConfig:
		w.send(pkConfig, id, []byte{statusOK, 1}, nil)
	case pkSetAlt:
		w.send(pkAlt, id, []byte{statusOK, b[0], b[1]}, nil)
	case pkGetAlt:
		w.send(pkAlt, id, []byte{statusOK, b[0], 0}, nil)
	case pkStartIntr, pkStopIntr:
		w.send(pkIntr, id, []byte{statusOK, b[0]}, nil)
	case pkCancel:
		for i, k := range w.want {
			if k == id {
				w.want, w.size = append(w.want[:i:i], w.want[i+1:]...), append(w.size[:i:i], w.size[i+1:]...)
				w.bulk(id, epIn, statusCancel, nil, 0)
				break
			}
		}
	case pkControl:
		w.control(id, b)
	case pkBulk:
		size := int(binary.LittleEndian.Uint16(b[2:])) | int(binary.LittleEndian.Uint16(b[8:]))<<16
		if b[0]&0x80 != 0 {
			w.want, w.size = append(w.want, id), append(w.size, size)
		} else {
			w.bulk(id, b[0], statusOK, nil, len(b)-10)
			w.command(b[10:])
		}
		w.pump()
	}
}

func (w *wire) bulk(id uint64, ep, status byte, data []byte, n int) {
	if data != nil {
		n = len(data)
	}
	w.send(pkBulk, id, []byte{ep, status, byte(n), byte(n >> 8), 0, 0, 0, 0, byte(n >> 16), byte(n >> 24)}, data)
}

func (w *wire) control(id uint64, b []byte) {
	request, kind := b[1], b[2]
	value, index, length := binary.LittleEndian.Uint16(b[4:]), binary.LittleEndian.Uint16(b[6:]), binary.LittleEndian.Uint16(b[8:])
	var data []byte
	status := byte(statusOK)
	switch {
	case kind&0x60 == 0 && request == 6: // 설명서 읽기
		switch value >> 8 {
		case 1:
			data = device
		case 2:
			data = config
		case 3:
			data = names[byte(value)]
		case 6:
			data = qualifier
		}
		if data == nil {
			status = statusStall
		}
	case kind&0x60 == 0 && request == 0:
		data = []byte{1, 0}
	case kind&0x60 == 0: // 멈춤 풀기 따위
	case kind == 0xC0 && request == vendorRequest && index == 4:
		data = compatible
	case kind == 0xA1 && request == 0x67: // 장치 상태: 정상
		data = []byte{4, 0, 0x01, 0x20}
	case kind == 0x21 && request == 0x64: // 하던 것을 그만두라고 함
		w.out = nil
	default:
		status = statusStall
	}
	if int(length) < len(data) {
		data = data[:length]
	}
	h := append([]byte(nil), b[:10]...)
	h[3] = status
	binary.LittleEndian.PutUint16(h[8:], uint16(len(data)))
	w.send(pkControl, id, h, data)
}

// command 는 컴퓨터가 보낸 명령 꾸러미를 받아 답을 줄에 세운다.
func (w *wire) command(b []byte) {
	w.cmd = append(w.cmd, b...)
	for len(w.cmd) >= 12 {
		size := int(binary.LittleEndian.Uint32(w.cmd))
		if size < 12 {
			w.cmd = nil
			return
		}
		if len(w.cmd) < size {
			return
		}
		c := w.cmd[:size]
		w.cmd = w.cmd[size:]
		if binary.LittleEndian.Uint16(c[4:]) != 1 { // 컴퓨터가 보내는 자료는 쓰지 않는다
			continue
		}
		op, trans := binary.LittleEndian.Uint16(c[6:]), binary.LittleEndian.Uint32(c[8:])
		var a [5]uint32
		for i := 0; i < 5 && 16+i*4 <= size; i++ {
			a[i] = binary.LittleEndian.Uint32(c[12+i*4:])
		}
		r := w.g.do(op, a)
		if w.Log != nil {
			w.Log("%04X %X → %04X 자료 %d", op, a[:(size-12)/4], r.code, max(int64(len(r.data)), r.n))
		}
		box := func(kind uint16, code uint16, n int64) []byte {
			h := binary.LittleEndian.AppendUint32(nil, uint32(min(n+12, 0xFFFFFFFF)))
			h = binary.LittleEndian.AppendUint16(h, kind)
			h = binary.LittleEndian.AppendUint16(h, code)
			return binary.LittleEndian.AppendUint32(h, trans)
		}
		if r.hasData && r.code == ok {
			t := &transfer{}
			if r.file != "" {
				f, err := os.Open(r.file)
				if err == nil {
					_, _ = f.Seek(r.off, io.SeekStart)
				}
				t.head, t.f, t.left = box(2, op, r.n), f, r.n
			} else {
				t.head = append(box(2, op, int64(len(r.data))), r.data...)
			}
			t.end = (int64(len(t.head))+t.left)%packetSize == 0
			w.out = append(w.out, t)
		}
		t := &transfer{head: box(3, r.code, int64(len(r.params)*4))}
		for _, v := range r.params {
			t.head = binary.LittleEndian.AppendUint32(t.head, v)
		}
		w.out = append(w.out, t)
	}
}

// pump 는 컴퓨터가 달라고 한 만큼씩 내보낸다.
func (w *wire) pump() {
	for len(w.want) > 0 && len(w.out) > 0 {
		id, size, t := w.want[0], w.size[0], w.out[0]
		w.want, w.size = w.want[1:], w.size[1:]
		n := min(int64(size), int64(len(t.head))+t.left)
		data := make([]byte, 0, n)
		if k := min(len(t.head), int(n)); k > 0 {
			data = append(data, t.head[:k]...)
			t.head = t.head[k:]
		}
		if rest := n - int64(len(data)); rest > 0 {
			b := make([]byte, rest)
			if t.f != nil {
				_, _ = io.ReadFull(t.f, b)
			}
			data = append(data, b...)
			t.left -= rest
		}
		if len(t.head) == 0 && t.left == 0 {
			if t.end && n == int64(size) { // 딱 맞게 채웠다. 끝났다는 빈 꾸러미를 다음 요청에 준다
				t.end = false
			} else {
				if t.f != nil {
					t.f.Close()
				}
				w.out = w.out[1:]
			}
		}
		w.bulk(id, epIn, statusOK, data, len(data))
	}
}
