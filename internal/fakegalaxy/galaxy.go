// Package fakegalaxy 는 시험용 가짜 갤럭시다. 폴더 하나를 휴대폰처럼 내보인다.
//
// 두 가지로 쓴다. redir.go 는 QEMU 안의 진짜 Windows 에 USB 로 꽂는 가상 휴대폰이고(안드로이드의 MTP 답을 흉내 낸다),
// session.go 는 Windows 없이 화면과 옮기기를 시험할 때 쓴다.
package fakegalaxy

import (
	"bytes"
	"encoding/binary"
	"image"
	_ "image/jpeg"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
)

// Object 는 휴대폰 안의 파일이나 폴더 하나다.
type Object struct {
	Handle, Parent, Storage uint32
	Name, Path              string
	Dir                     bool
	Size                    int64
	Mod                     time.Time
}

// Galaxy 는 가짜 휴대폰이다. root 바로 아래의 폴더 하나하나가 저장 공간이 된다.
type Galaxy struct {
	mu      sync.Mutex
	Root    string
	Allowed bool // 휴대폰에서 '허용'을 눌렀는지
	Plugged bool
	Rate    int64 // 초당 바이트. 0이면 제한 없음
	Fail    string
	Slow    bool // 한꺼번에 묻는 명령을 모르는 휴대폰
	stores  []string
	objects map[uint32]*Object
	kids    map[uint32][]uint32 // 부모 → 자식. 저장 공간 바로 아래는 저장 공간 번호로 찾는다
	next    uint32
	wire    *wire            // 지금 꽂혀 있는 가상 케이블
	freed   map[uint32]int64 // 지워서 비운 자리
}

// New 는 root 폴더로 휴대폰을 만든다.
func New(root string) (*Galaxy, error) {
	g := &Galaxy{Root: root, Allowed: true, Plugged: true, freed: map[uint32]int64{}}
	return g, g.Scan()
}

func storeID(i int) uint32 { return uint32(i+1)<<16 | 1 }

// Scan 은 파일을 다시 살핀다. 진짜 안드로이드처럼 다시 꽂으면 번호가 바뀐다.
func (g *Galaxy) Scan() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.objects, g.kids, g.stores = map[uint32]*Object{}, map[uint32][]uint32{}, nil
	entries, err := os.ReadDir(g.Root)
	if err != nil {
		return err
	}
	g.next += 3
	var walk func(dir string, store, parent uint32) error
	walk = func(dir string, store, parent uint32) error {
		list, err := os.ReadDir(filepath.Join(g.Root, filepath.FromSlash(dir)))
		if err != nil {
			return err
		}
		for _, e := range list {
			st, err := e.Info()
			if err != nil {
				return err
			}
			g.next++
			o := &Object{Handle: g.next, Storage: store, Name: e.Name(), Path: dir + "/" + e.Name(), Dir: e.IsDir(), Mod: st.ModTime()}
			if parent != store {
				o.Parent = parent
			}
			if !o.Dir {
				o.Size = st.Size()
			}
			g.objects[o.Handle] = o
			g.kids[parent] = append(g.kids[parent], o.Handle)
			if o.Dir {
				if err := walk(o.Path, store, o.Handle); err != nil {
					return err
				}
			}
		}
		return nil
	}
	sort.SliceStable(entries, func(i, j int) bool {
		return !strings.HasPrefix(entries[i].Name(), "SD") && strings.HasPrefix(entries[j].Name(), "SD")
	}) // SD 카드는 뒤에
	for _, e := range entries {
		if e.IsDir() {
			g.stores = append(g.stores, e.Name())
			if err := walk(e.Name(), storeID(len(g.stores)-1), storeID(len(g.stores)-1)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *Galaxy) file(o *Object) string { return filepath.Join(g.Root, filepath.FromSlash(o.Path)) }

func (g *Galaxy) remove(h uint32) bool {
	o := g.objects[h]
	if o == nil || os.RemoveAll(g.file(o)) != nil {
		return false
	}
	delete(g.objects, h)
	g.freed[o.Storage] += o.Size
	p := o.Parent
	if p == 0 {
		p = o.Storage
	}
	for i, k := range g.kids[p] {
		if k == h {
			g.kids[p] = append(g.kids[p][:i:i], g.kids[p][i+1:]...)
			break
		}
	}
	return true
}

// thumb 은 안드로이드처럼 사진의 작은 사진을 준다. 동영상은 주지 않는다.
func (g *Galaxy) thumb(o *Object) []byte {
	b, err := os.ReadFile(filepath.Join(g.Root, "..", "thumbs", filepath.FromSlash(o.Path)+".jpg"))
	if err == nil {
		return b
	}
	if b, err = os.ReadFile(g.file(o)); err == nil && len(b) < 200<<10 {
		if _, kind, err := image.DecodeConfig(bytes.NewReader(b)); err == nil && kind == "jpeg" {
			return b
		}
	}
	return nil
}

var formats = map[string]uint16{".jpg": 0x3801, ".jpeg": 0x3801, ".heic": 0x3812, ".png": 0x380B, ".gif": 0x3807, ".mp4": 0xB982, ".mov": 0x300D, ".dng": 0x3811}

func format(o *Object) uint16 {
	if o.Dir {
		return 0x3001
	}
	if f := formats[strings.ToLower(path.Ext(o.Name))]; f != 0 {
		return f
	}
	return 0x3000
}

// ---------------------------------------------------------------- MTP 답

type packet struct{ bytes.Buffer }

func (p *packet) n8(v ...uint8) { p.Write(v) }
func (p *packet) n16(vs ...uint16) {
	for _, v := range vs {
		p.Write(binary.LittleEndian.AppendUint16(nil, v))
	}
}
func (p *packet) n32(vs ...uint32) {
	for _, v := range vs {
		p.Write(binary.LittleEndian.AppendUint32(nil, v))
	}
}
func (p *packet) n64(v uint64) { p.Write(binary.LittleEndian.AppendUint64(nil, v)) }
func (p *packet) str(s string) {
	if s == "" {
		p.n8(0)
		return
	}
	u := append(utf16.Encode([]rune(s)), 0)
	p.n8(uint8(len(u)))
	p.n16(u...)
}
func (p *packet) list16(v []uint16) { p.n32(uint32(len(v))); p.n16(v...) }
func (p *packet) list32(v []uint32) { p.n32(uint32(len(v))); p.n32(v...) }

const (
	ok              = 0x2001
	unsupported     = 0x2005
	badParam        = 0x2006
	badObject       = 0x2009
	noThumb         = 0x2010
	badDepth        = 0xA808
	accessDenied    = 0x200F
	badPropertyCode = 0xA801
)

var fileProps = []uint16{0xDC01, 0xDC02, 0xDC03, 0xDC04, 0xDC07, 0xDC09, 0xDC41, 0xDC0B, 0xDC44, 0xDCE0, 0xDC4E}

func kind(code uint16) uint16 {
	switch code {
	case 0xDC01, 0xDC0B:
		return 6
	case 0xDC02, 0xDC03:
		return 4
	case 0xDC04:
		return 8
	case 0xDC41:
		return 10
	}
	return 0xFFFF
}

func (p *packet) value(o *Object, code uint16) {
	switch code {
	case 0xDC01:
		p.n32(o.Storage)
	case 0xDC02:
		p.n16(format(o))
	case 0xDC03:
		p.n16(0)
	case 0xDC04:
		p.n64(uint64(o.Size))
	case 0xDC09, 0xDC4E:
		p.str(o.Mod.Format("20060102T150405"))
	case 0xDC0B:
		p.n32(o.Parent)
	case 0xDC41:
		p.n64(uint64(o.Handle))
		p.n64(uint64(o.Mod.Unix()))
	case 0xDC44, 0xDCE0:
		p.str(strings.TrimSuffix(o.Name, path.Ext(o.Name)))
	default:
		p.str(o.Name)
	}
}

// answer 는 명령 하나의 답이다. 파일 내용은 크므로 file 로 돌려준다.
type answer struct {
	code    uint16
	params  []uint32
	data    []byte
	hasData bool
	file    string
	off, n  int64
}

func (g *Galaxy) find(store, form, parent uint32) (out []uint32, good bool) {
	switch {
	case parent == 0: // 모두
		for h := range g.objects {
			out = append(out, h)
		}
		sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	case parent == 0xFFFFFFFF:
		for i := range g.stores {
			if store == 0xFFFFFFFF || store == 0 || store == storeID(i) {
				out = append(out, g.kids[storeID(i)]...)
			}
		}
	default:
		if g.objects[parent] == nil {
			return nil, false
		}
		out = append(out, g.kids[parent]...)
	}
	if form != 0 {
		some := out[:0]
		for _, h := range out {
			if uint32(format(g.objects[h])) == form {
				some = append(some, h)
			}
		}
		out = some
	}
	return out, true
}

// do 는 안드로이드의 MtpServer, MtpDatabase 처럼 답한다.
func (g *Galaxy) do(op uint16, a [5]uint32) answer {
	g.mu.Lock()
	defer g.mu.Unlock()
	var p packet
	give := func() answer { return answer{code: ok, data: p.Bytes(), hasData: true} }
	fail := func(code uint16) answer { return answer{code: code} }
	switch op {
	case 0x1001:
		p.n16(100)
		p.n32(6)
		p.n16(100)
		p.str("microsoft.com: 1.0; android.com: 1.0;")
		p.n16(0)
		ops := []uint16{0x1001, 0x1002, 0x1003, 0x1004, 0x1005, 0x1006, 0x1007, 0x1008, 0x1009, 0x100A, 0x100B, 0x100C, 0x100D, 0x1010, 0x1014, 0x1015, 0x1016, 0x1017, 0x1019, 0x101A, 0x101B,
			0x9801, 0x9802, 0x9803, 0x9804, 0x9805, 0x95C1, 0x95C2, 0x95C3, 0x95C4, 0x95C5}
		if g.Slow {
			ops = ops[:21]
			ops = append(ops, 0x9801, 0x9802, 0x9803)
		}
		p.list16(ops)
		p.list16([]uint16{0x4002, 0x4003, 0x4004, 0x4005, 0x4006, 0x400C})
		p.list16([]uint16{0xD401, 0xD402, 0x5003, 0x5001, 0xD407})
		p.list16(nil)
		p.list16([]uint16{0x3000, 0x3001, 0x3004, 0x3005, 0x3008, 0x3009, 0x300B, 0x3801, 0x3802, 0x3804, 0x3807, 0x3808, 0x380B, 0x380D, 0xB901, 0xB902, 0xB903, 0xB982, 0xB983, 0xB984, 0xBA05, 0xBA10, 0xBA11, 0xBA14, 0xBA82, 0xB906, 0x3811, 0x3812})
		p.str("samsung")
		p.str("SM-S921N")
		p.str("1.0")
		p.str("R3CX90FAKE")
		return give()
	case 0x1002, 0x1003, 0x1010:
		return fail(ok)
	case 0x1004:
		var ids []uint32
		if g.Allowed {
			for i := range g.stores {
				ids = append(ids, storeID(i))
			}
		}
		p.list32(ids)
		return give()
	case 0x1005:
		i := int(a[0]>>16) - 1
		if i < 0 || i >= len(g.stores) {
			return fail(0x2008)
		}
		p.n16(uint16(3+min(i, 1)), 2, 0)
		p.n64(uint64(256e9))
		p.n64(uint64(31e9 + g.freed[a[0]]))
		p.n32(0xFFFFFFFF)
		p.str(g.stores[i])
		p.str("")
		return give()
	case 0x1006, 0x1007:
		if !g.Allowed {
			return fail(0x2008)
		}
		h, good := g.find(a[0], a[1], a[2])
		if !good {
			return fail(badObject)
		}
		if op == 0x1006 {
			return answer{code: ok, params: []uint32{uint32(len(h))}}
		}
		p.list32(h)
		return give()
	case 0x1014, 0x1015:
		text, form := "", false
		switch a[0] {
		case 0xD402:
			text = "Galaxy S24"
		case 0xD401:
		case 0x5003:
			text = "1080x2340"
		case 0x5001:
			if op == 0x1015 {
				p.n8(80)
				return give()
			}
			p.n16(0x5001, 2)
			p.n8(0, 100, 80, 1, 0, 100, 1)
			return give()
		case 0xD407:
			if op == 0x1015 {
				p.n32(3)
				return give()
			}
			p.n16(0xD407, 6)
			p.n8(0)
			p.n32(3, 3)
			p.n8(0)
			return give()
		default:
			return fail(0x200A)
		}
		if op == 0x1014 {
			p.n16(uint16(a[0]), 0xFFFF)
			p.n8(uint8(map[bool]int{true: 1}[a[0] == 0xD402]))
			p.str("")
			p.str(text)
			p.n8(0)
			_ = form
			return give()
		}
		p.str(text)
		return give()
	case 0x9801:
		p.list16(fileProps)
		return give()
	case 0x9802:
		code := uint16(a[0])
		p.n16(code, kind(code))
		p.n8(uint8(map[bool]int{true: 1}[code == 0xDC07]))
		switch kind(code) {
		case 6:
			p.n32(0)
		case 4:
			p.n16(0)
		case 8:
			p.n64(0)
		case 10:
			p.n64(0)
			p.n64(0)
		default:
			p.n8(0)
		}
		p.n32(0)
		if code == 0xDC09 || code == 0xDC4E {
			p.n8(3) // 시각
		} else {
			p.n8(0)
		}
		return give()
	case 0x9805:
		if g.Slow {
			return fail(unsupported)
		}
		handle, form, code, group, depth := a[0], a[1], a[2], a[3], a[4]
		if code == 0 {
			if group == 0 {
				return fail(badParam)
			}
			return fail(0xA807)
		}
		if depth == 0xFFFFFFFF && (handle == 0 || handle == 0xFFFFFFFF) {
			handle, depth = 0xFFFFFFFF, 0
		}
		if depth > 1 {
			return fail(badDepth)
		}
		var list []uint32
		switch {
		case handle == 0xFFFFFFFF:
			list, _ = g.find(0xFFFFFFFF, form, 0)
		case handle == 0 || depth == 1:
			parent := handle
			if handle == 0 {
				parent = 0xFFFFFFFF
			}
			var good bool
			if list, good = g.find(0xFFFFFFFF, form, parent); !good {
				return fail(badObject)
			}
		}
		if handle != 0 && handle != 0xFFFFFFFF {
			if g.objects[handle] == nil {
				return fail(badObject)
			}
			if form == 0 || uint32(format(g.objects[handle])) == form {
				list = append(list, handle)
			}
		}
		props := []uint16{uint16(code)}
		if code == 0xFFFFFFFF {
			props = fileProps
		}
		p.n32(uint32(len(list) * len(props)))
		for _, h := range list {
			for _, c := range props {
				p.n32(h)
				p.n16(c, kind(c))
				p.value(g.objects[h], c)
			}
		}
		return give()
	}
	o := g.objects[a[0]]
	if o == nil {
		switch op {
		case 0x1008, 0x1009, 0x100A, 0x100B, 0x101B, 0x9803, 0x95C1:
			return fail(badObject)
		}
		return fail(unsupported)
	}
	switch op {
	case 0x1008:
		thumb := uint32(0)
		if t := g.thumb(o); t != nil {
			thumb = uint32(len(t))
		}
		p.n32(o.Storage)
		p.n16(format(o), 0)
		p.n32(uint32(min(o.Size, 0xFFFFFFFF)))
		p.n16(0x3808)
		p.n32(thumb, 160, 120, 4000, 3000, 24, o.Parent)
		assoc := uint16(0)
		if o.Dir {
			assoc = 1
		}
		p.n16(assoc)
		p.n32(0, 0)
		p.str(o.Name)
		p.str(o.Mod.Format("20060102T150405"))
		p.str(o.Mod.Format("20060102T150405"))
		p.str("")
		return give()
	case 0x9803:
		p.value(o, uint16(a[1]))
		return give()
	case 0x1009:
		if o.Dir {
			return fail(0x2009)
		}
		return answer{code: ok, hasData: true, file: g.file(o), n: o.Size}
	case 0x101B:
		off := int64(a[1])
		n := max(0, min(int64(a[2]), o.Size-off))
		return answer{code: ok, params: []uint32{uint32(n)}, hasData: true, file: g.file(o), off: off, n: n}
	case 0x95C1:
		off := int64(a[1]) | int64(a[2])<<32
		n := max(0, min(int64(a[3]), o.Size-off))
		return answer{code: ok, params: []uint32{uint32(n)}, hasData: true, file: g.file(o), off: off, n: n}
	case 0x100A:
		t := g.thumb(o)
		if t == nil {
			return fail(noThumb)
		}
		p.Write(t)
		return give()
	case 0x100B:
		if g.Fail == "delete" || !g.remove(a[0]) {
			return fail(accessDenied)
		}
		return fail(ok)
	}
	return fail(unsupported)
}
