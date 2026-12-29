//go:build windows

package wpd

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 함수 번호와 식별자는 Windows SDK 의 PortableDeviceApi.idl, PortableDeviceTypes.idl, PortableDevice.h 를 따른다.

type key struct {
	group windows.GUID
	pid   uint32
}

func guid(s string) windows.GUID {
	g, err := windows.GUIDFromString("{" + s + "}")
	if err != nil {
		panic(err)
	}
	return g
}

var (
	clsidManager = guid("0af10cec-2ecd-4b92-9581-34f6ae0637f3")
	iidManager   = guid("a1567595-4c2f-4574-a6fa-ecef917b9a40")
	clsidDevice  = guid("f7c0039a-4762-488a-b4b3-760ef9a1ba9b") // 어느 스레드에서나 쓸 수 있는 판
	iidDevice    = guid("625e2df8-6392-4cf0-9ad1-3cfa5f17775c")
	clsidValues  = guid("0c15d503-d017-47ce-9016-7b3f978721cc")
	iidValues    = guid("6848f6f2-3155-4f86-b6f5-263eeeab3143")
	clsidKeys    = guid("de2d022d-2480-43be-97f0-d1fa2cf98f4f")
	iidKeys      = guid("dada2357-e0ad-492e-98db-dd61c53ba353")
	clsidList    = guid("08a99e2f-6d6d-4b80-af5a-baf2bcbe4cb9")
	iidList      = guid("89b2e422-4f1b-4316-bcef-a44afea83eb3")

	objectGroup = guid("ef6b490d-5cd8-437a-affc-da8b60ee4a3c")
	clientGroup = guid("204d9f0c-2292-4080-9f42-40664e70f859")

	objectName      = key{objectGroup, 4}
	objectType      = key{objectGroup, 7}
	objectSize      = key{objectGroup, 11}
	objectFile      = key{objectGroup, 12}
	objectCreated   = key{objectGroup, 18}
	objectModified  = key{objectGroup, 19}
	objectKeywords  = key{objectGroup, 15}
	objectAuthored  = key{objectGroup, 20}
	objectCanDelete = key{objectGroup, 26}

	clientName     = key{clientGroup, 2}
	clientMajor    = key{clientGroup, 3}
	clientMinor    = key{clientGroup, 4}
	clientRevision = key{clientGroup, 5}
	clientSecurity = key{clientGroup, 8}

	resourceThumb = key{guid("c7c407ba-98fa-46b5-9960-23fec124cfde"), 0}

	typeFolder     = guid("27e2e392-a111-48e0-ab0c-e17705a05f85")
	typeFunctional = guid("99ed0160-17ff-4c44-9d98-1d7a6f941921")
)

var (
	ole32            = windows.NewLazySystemDLL("ole32.dll")
	coCreateInstance = ole32.NewProc("CoCreateInstance")
	propVariantClear = ole32.NewProc("PropVariantClear")
)

// com 은 COM 개체 하나다. 개체의 첫 자리에는 함수 주소표가 있다.
type com struct{ p **[64]uintptr }

// call 은 i 번째 함수를 부른다. 넘기는 주소들이 부르는 동안 옮겨지지 않게 해야 한다.
//
//go:uintptrescapes
func (o *com) call(i int, args ...uintptr) (uintptr, error) {
	r, _, _ := syscall.SyscallN((*o.p)[i], append([]uintptr{uintptr(unsafe.Pointer(o.p))}, args...)...)
	if int32(r) < 0 {
		return r, HRESULT(uint32(r))
	}
	return r, nil
}

func (o *com) release() {
	if o != nil && o.p != nil {
		_, _ = o.call(2)
		o.p = nil
	}
}

func create(clsid, iid *windows.GUID) (*com, error) {
	o := &com{}
	r, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(clsid)), 0, 1, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&o.p)))
	if int32(r) < 0 {
		return nil, HRESULT(uint32(r))
	}
	return o, nil
}

func take(p *uint16) string {
	if p == nil {
		return ""
	}
	s := windows.UTF16PtrToString(p)
	windows.CoTaskMemFree(unsafe.Pointer(p))
	return s
}

// variant 는 PROPVARIANT(64비트에서 24바이트)다.
type variant struct {
	vt   uint16
	_    [3]uint16
	data uint64
	_    uint64
}

// Do 는 이 고루틴을 한 스레드에 묶고 COM 을 쓸 준비를 한 뒤 f 를 부른다. 아래의 모든 것은 이 안에서 쓴다.
func Do(f func() error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err == nil || errors.Is(err, syscall.Errno(1)) { // S_FALSE: 이미 되어 있음
		defer windows.CoUninitialize()
	}
	return f()
}

var interfaceWPD = guid("6ac27878-a6fa-4155-ba85-f98f491d4f33")

// Present 는 지금 꽂혀 있는 장치들의 자리다. 장치를 깨우지 않아 자주 불러도 된다.
func Present() []string {
	list, _ := windows.CM_Get_Device_Interface_List("", &interfaceWPD, windows.CM_GET_DEVICE_INTERFACE_LIST_PRESENT)
	out := list[:0]
	for _, id := range list {
		if low := strings.ToLower(id); id != "" && !strings.Contains(low, "wpdbusenum") && !strings.Contains(low, "umb#") {
			out = append(out, id)
		}
	}
	return out
}

// Devices 는 USB 로 연결된 휴대폰들이다. USB 메모리 같은 저장 장치는 뺀다.
func Devices() ([]Device, error) {
	m, err := create(&clsidManager, &iidManager)
	if err != nil {
		return nil, err
	}
	defer m.release()
	_, _ = m.call(4) // 방금 꽂은 장치도 보이게 목록을 새로 읽는다
	var n uint32
	if _, err = m.call(3, 0, uintptr(unsafe.Pointer(&n))); err != nil || n == 0 {
		return nil, err
	}
	ids := make([]*uint16, n)
	if _, err = m.call(3, uintptr(unsafe.Pointer(&ids[0])), uintptr(unsafe.Pointer(&n))); err != nil {
		return nil, err
	}
	var out []Device
	for _, p := range ids[:min(int(n), len(ids))] {
		id := take(p)
		low := strings.ToLower(id)
		if id == "" || strings.Contains(low, "wpdbusenum") || strings.Contains(low, "umb#") {
			continue
		}
		d := Device{ID: id, Name: m.about(5, id), Maker: m.about(7, id)}
		if d.Name == "" {
			d.Name = m.about(6, id)
		}
		d.Apple = strings.Contains(low, "vid_05ac") || strings.Contains(strings.ToLower(d.Maker), "apple")
		out = append(out, d)
	}
	return out, nil
}

// Phones 는 아이폰들의 장치 자리다.
func Phones() ([]string, error) {
	all, err := Devices()
	var out []string
	for _, d := range all {
		if d.Apple {
			out = append(out, d.ID)
		}
	}
	return out, err
}

// about 은 장치의 이름(5), 설명(6), 제조사(7)다.
func (o *com) about(i int, id string) string {
	var n uint32
	w, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return ""
	}
	_, _ = o.call(i, uintptr(unsafe.Pointer(w)), 0, uintptr(unsafe.Pointer(&n)))
	if n == 0 || n > 4096 {
		return ""
	}
	buf := make([]uint16, n+1)
	if _, err := o.call(i, uintptr(unsafe.Pointer(w)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); err != nil {
		return ""
	}
	return windows.UTF16ToString(buf)
}

// Session 은 열어 둔 아이폰 하나다.
type Session struct {
	device, content, props, keys *com
	slow                         bool
	open                         map[*Stream]bool // 아직 닫지 않은 파일들
}

// Open 은 아이폰을 연다. 잠겨 있으면 열리더라도 안이 비어 보인다.
func Open(id string) (s *Session, err error) {
	s = &Session{}
	defer func() {
		if err != nil {
			s.Close()
			s = nil
		}
	}()
	about, err := create(&clsidValues, &iidValues)
	if err != nil {
		return
	}
	defer about.release()
	name, _ := windows.UTF16PtrFromString("MoveBox")
	if _, err = about.call(7, uintptr(unsafe.Pointer(&clientName)), uintptr(unsafe.Pointer(name))); err != nil {
		return
	}
	for _, v := range []struct {
		k *key
		n uint32
	}{{&clientMajor, 1}, {&clientMinor, 0}, {&clientRevision, 0}, {&clientSecurity, 2 << 16}} {
		if _, err = about.call(9, uintptr(unsafe.Pointer(v.k)), uintptr(v.n)); err != nil {
			return
		}
	}
	if s.device, err = create(&clsidDevice, &iidDevice); err != nil {
		return
	}
	w, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return
	}
	if _, err = s.device.call(3, uintptr(unsafe.Pointer(w)), uintptr(unsafe.Pointer(about.p))); err != nil {
		return
	}
	s.content, s.props = &com{}, &com{}
	if _, err = s.device.call(5, uintptr(unsafe.Pointer(&s.content.p))); err != nil {
		return
	}
	if _, err = s.content.call(4, uintptr(unsafe.Pointer(&s.props.p))); err != nil {
		return
	}
	if s.keys, err = create(&clsidKeys, &iidKeys); err != nil {
		return
	}
	for _, k := range []*key{&objectFile, &objectName, &objectType, &objectSize, &objectCreated, &objectModified, &objectAuthored, &objectCanDelete, &objectKeywords} {
		if _, err = s.keys.call(5, uintptr(unsafe.Pointer(k))); err != nil {
			return
		}
	}
	return
}

// Close 는 휴대폰을 놓아준다. 열어 둔 파일도 여기서 모두 닫는다. COM 을 거둔 뒤에 닫으면 프로그램이 통째로 꺼진다.
func (s *Session) Close() {
	for st := range s.open {
		st.Close()
	}
	s.keys.release()
	s.props.release()
	s.content.release()
	if s.device != nil && s.device.p != nil {
		_, _ = s.device.call(8)
		s.device.release()
	}
}

func (s *Session) children(parent string) ([]string, error) {
	w, err := windows.UTF16PtrFromString(parent)
	if err != nil {
		return nil, err
	}
	e := &com{}
	if _, err = s.content.call(3, 0, uintptr(unsafe.Pointer(w)), 0, uintptr(unsafe.Pointer(&e.p))); err != nil {
		return nil, err
	}
	defer e.release()
	var out []string
	for {
		ids := make([]*uint16, 100)
		var n uint32
		r, err := e.call(3, uintptr(len(ids)), uintptr(unsafe.Pointer(&ids[0])), uintptr(unsafe.Pointer(&n)))
		if err != nil {
			return out, err
		}
		for _, p := range ids[:min(int(n), len(ids))] {
			out = append(out, take(p))
		}
		if r != 0 || n == 0 { // S_FALSE: 더 없음
			return out, nil
		}
	}
}

func (s *Session) values(id string) (*com, error) {
	w, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return nil, err
	}
	v := &com{}
	_, err = s.props.call(5, uintptr(unsafe.Pointer(w)), uintptr(unsafe.Pointer(s.keys.p)), uintptr(unsafe.Pointer(&v.p)))
	return v, err
}

// Look 은 하나만 다시 본다. 지우기 바로 전에 그 번호가 아직 같은 파일인지 확인한다.
func (s *Session) Look(id string) (Object, error) {
	v, err := s.values(id)
	defer v.release()
	if err != nil {
		return Object{}, err
	}
	o, _ := v.object(id, "")
	return o, nil
}

func (o *com) text(k *key) string {
	var p *uint16
	if _, err := o.call(8, uintptr(unsafe.Pointer(k)), uintptr(unsafe.Pointer(&p))); err != nil {
		return ""
	}
	return take(p)
}

func (o *com) guid(k *key) windows.GUID {
	var g windows.GUID
	_, _ = o.call(28, uintptr(unsafe.Pointer(k)), uintptr(unsafe.Pointer(&g)))
	return g
}

func (o *com) date(k *key) time.Time {
	var v variant
	if _, err := o.call(6, uintptr(unsafe.Pointer(k)), uintptr(unsafe.Pointer(&v))); err != nil {
		return time.Time{}
	}
	defer propVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	if v.vt != 7 { // VT_DATE: 1899년 12월 30일부터 센 날수
		return time.Time{}
	}
	days := *(*float64)(unsafe.Pointer(&v.data))
	if days < 1 || days > 200000 {
		return time.Time{}
	}
	return time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).Add(time.Duration(days * 86400 * float64(time.Second))).Round(time.Second)
}

func (o *com) object(id, folder string) (Object, windows.GUID) {
	x := Object{ID: id, Folder: folder, Name: o.text(&objectFile), CanDelete: true}
	if x.Name == "" {
		x.Name = o.text(&objectName)
	}
	var size uint64
	if _, err := o.call(14, uintptr(unsafe.Pointer(&objectSize)), uintptr(unsafe.Pointer(&size))); err == nil {
		x.Size = int64(size)
	}
	for _, k := range []*key{&objectAuthored, &objectCreated, &objectModified} {
		if x.Created = o.date(k); !x.Created.IsZero() {
			break
		}
	}
	var yes int32
	if _, err := o.call(24, uintptr(unsafe.Pointer(&objectCanDelete)), uintptr(unsafe.Pointer(&yes))); err == nil {
		x.CanDelete = yes != 0
	}
	x.Tag = parseTag(o.text(&objectKeywords))
	kind := o.guid(&objectType)
	x.Dir = kind == typeFolder || kind == typeFunctional
	return x, kind
}

// Walk 은 아이폰 안의 모든 파일을 each 에 넘긴다. enter 가 거짓이면 그 폴더는 들어가지 않는다. 이름조차 알 수 없는 것은 빈 이름으로 넘긴다.
func (s *Session) Walk(ctx context.Context, enter func(folder string) bool, each func(Object)) error {
	var visit func(id, name string, level int) error
	visit = func(id, name string, level int) error {
		if level > 6 {
			return nil
		}
		ids, err := s.children(id)
		if err != nil {
			return err
		}
		for _, child := range ids {
			if err := ctx.Err(); err != nil {
				return err
			}
			v, err := s.values(child)
			if err != nil {
				v.release()
				if Lost(err) || err == AccessDenied {
					return err
				}
				each(Object{ID: child, Folder: name})
				continue
			}
			x, kind := v.object(child, name)
			v.release()
			switch {
			case kind == typeFolder || kind == typeFunctional || level == 0:
				if level == 0 || enter == nil || enter(x.Name) {
					if err := visit(child, x.Name, level+1); err != nil {
						return err
					}
				}
			default:
				each(x)
			}
		}
		return nil
	}
	return visit("DEVICE", "", 0)
}

// Tag 는 파일의 꼬리표를 휴대폰에 바로 묻는다. Windows 가 목록과 함께 주지 않을 때 쓴다.
func (s *Session) Tag(id string) (Tag, error) {
	var handle uint32
	if n, _ := fmt.Sscanf(id, "o%X", &handle); n != 1 || handle == 0 || handle == allObjects {
		return Tag{}, Unsupported
	}
	b, err := s.MTP(opObjectInfo, []uint32{handle}, 1<<20)
	if err != nil {
		return Tag{}, err
	}
	_, words, ok := parseInfo(b)
	if !ok {
		return Tag{}, Unsupported
	}
	return parseTag(words), nil
}

// Delete 는 파일들을 지우고, 하나하나의 결과를 돌려준다.
func (s *Session) Delete(ids []string) ([]error, error) {
	list, err := create(&clsidList, &iidList)
	if err != nil {
		return nil, err
	}
	defer list.release()
	for _, id := range ids {
		w, err := windows.UTF16PtrFromString(id)
		if err != nil {
			return nil, err
		}
		v := variant{vt: 31, data: uint64(uintptr(unsafe.Pointer(w)))} // VT_LPWSTR. 목록이 글을 베껴 간다
		_, err = list.call(5, uintptr(unsafe.Pointer(&v)))
		runtime.KeepAlive(w)
		if err != nil {
			return nil, err
		}
	}
	results := &com{}
	_, err = s.content.call(8, 0, uintptr(unsafe.Pointer(list.p)), uintptr(unsafe.Pointer(&results.p)))
	out := make([]error, len(ids))
	if results.p == nil {
		for i := range out {
			out[i] = err
		}
		return out, err
	}
	defer results.release()
	for i := range out {
		var v variant
		if _, e := results.call(4, uintptr(i), uintptr(unsafe.Pointer(&v))); e != nil {
			out[i] = e
			continue
		}
		if h := uint32(v.data); v.vt == 10 && int32(h) < 0 { // VT_ERROR
			out[i] = HRESULT(h)
		}
		propVariantClear.Call(uintptr(unsafe.Pointer(&v)))
	}
	return out, nil
}

// Thumb 은 아이폰이 만들어 둔 작은 사진(JPEG)이다.
func (s *Session) Thumb(id string) ([]byte, error) {
	res := &com{}
	if _, err := s.content.call(5, uintptr(unsafe.Pointer(&res.p))); err != nil {
		return nil, err
	}
	defer res.release()
	w, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return nil, err
	}
	stream := &com{}
	var best uint32
	if _, err = res.call(5, uintptr(unsafe.Pointer(w)), uintptr(unsafe.Pointer(&resourceThumb)), 0, uintptr(unsafe.Pointer(&best)), uintptr(unsafe.Pointer(&stream.p))); err != nil {
		return nil, err
	}
	defer stream.release()
	var out []byte
	buf := make([]byte, max(4096, min(int(best), 1<<20)))
	for len(out) < 8<<20 {
		var n uint32
		r, err := stream.call(3, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&n)))
		if err != nil {
			return nil, err
		}
		out = append(out, buf[:min(int(n), len(buf))]...)
		if n == 0 || r != 0 {
			break
		}
	}
	return out, nil
}
