//go:build windows

package wpd

import (
	"encoding/binary"
	"fmt"
	"io"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	deviceGroup  = guid("26d4979a-e643-4626-9e2b-736dc0c92fdc")
	storageGroup = guid("01a3057a-74d6-4e80-bea7-dc4c212ce50a")
	commonGroup  = guid("f0422a9c-5dc8-4440-b5bd-5df28835658a")
	mtpGroup     = guid("4d545058-1a2e-4106-a357-771e0819fc56")

	deviceVersion  = key{deviceGroup, 3}
	deviceProtocol = key{deviceGroup, 6}
	deviceMaker    = key{deviceGroup, 7}
	deviceModel    = key{deviceGroup, 8}
	deviceSerial   = key{deviceGroup, 9}
	deviceFriendly = key{deviceGroup, 12}

	storageKind  = key{storageGroup, 2}
	storageTotal = key{storageGroup, 4}
	storageFree  = key{storageGroup, 5}

	resourceDefault = key{guid("e81e79be-34f0-41bf-b53f-f1a06ae87842"), 0}

	commonCategory = key{commonGroup, 1001}
	commonCommand  = key{commonGroup, 1002}
	commonResult   = key{commonGroup, 1003}

	mtpCode     = key{mtpGroup, 1001}
	mtpParams   = key{mtpGroup, 1002}
	mtpResponse = key{mtpGroup, 1003}
	mtpContext  = key{mtpGroup, 1006}
	mtpTotal    = key{mtpGroup, 1007}
	mtpWant     = key{mtpGroup, 1008}
	mtpGot      = key{mtpGroup, 1009}
	mtpData     = key{mtpGroup, 1012}
)

const (
	cmdReadStart = 13 // 자료를 받아 오는 MTP 명령
	cmdRead      = 15
	cmdReadEnd   = 17
)

func (o *com) number(k *key) (uint64, bool) {
	var big uint64
	if _, err := o.call(14, uintptr(unsafe.Pointer(k)), uintptr(unsafe.Pointer(&big))); err == nil {
		return big, true
	}
	var small uint32
	if _, err := o.call(10, uintptr(unsafe.Pointer(k)), uintptr(unsafe.Pointer(&small))); err == nil {
		return uint64(small), true
	}
	return 0, false
}

// all 은 개체의 모든 속성을 묻는다.
func (s *Session) all(id string, keys ...*key) (*com, error) {
	list, err := create(&clsidKeys, &iidKeys)
	if err != nil {
		return nil, err
	}
	defer list.release()
	for _, k := range keys {
		if _, err = list.call(5, uintptr(unsafe.Pointer(k))); err != nil {
			return nil, err
		}
	}
	w, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return nil, err
	}
	v := &com{}
	if _, err = s.props.call(5, uintptr(unsafe.Pointer(w)), uintptr(unsafe.Pointer(list.p)), uintptr(unsafe.Pointer(&v.p))); err != nil {
		v.release()
		return nil, err
	}
	return v, nil
}

// Details 는 휴대폰의 기종과 고유 번호다.
func (s *Session) Details() (Details, error) {
	v, err := s.all("DEVICE", &deviceFriendly, &deviceModel, &deviceMaker, &deviceVersion, &deviceSerial, &deviceProtocol)
	if err != nil {
		return Details{}, err
	}
	defer v.release()
	return Details{Name: v.text(&deviceFriendly), Model: v.text(&deviceModel), Maker: v.text(&deviceMaker), Version: v.text(&deviceVersion),
		Serial: v.text(&deviceSerial), Protocol: v.text(&deviceProtocol)}, nil
}

// Storages 는 휴대폰의 저장 공간들이다. 휴대폰에서 아직 허용하지 않았으면 비어 있다.
func (s *Session) Storages() ([]Storage, error) {
	ids, err := s.children("DEVICE")
	if err != nil {
		return nil, err
	}
	var out []Storage
	for _, id := range ids {
		v, err := s.all(id, &objectName, &storageKind, &storageTotal, &storageFree)
		if err != nil {
			if Gone(err) {
				return out, err
			}
			continue
		}
		st := Storage{ID: id, Name: v.text(&objectName)}
		total, ok := v.number(&storageTotal)
		free, _ := v.number(&storageFree)
		kind, _ := v.number(&storageKind)
		v.release()
		if !ok && !strings.HasPrefix(id, "s") { // 저장 공간이 아닌 것(연락처 같은 기능)
			continue
		}
		st.Total, st.Free, st.Removable = int64(total), int64(free), kind == 2 || kind == 4
		out = append(out, st)
	}
	return out, nil
}

// Space 는 저장 공간 하나의 크기와 남은 자리를 휴대폰에 바로 묻는다. Windows 가 들고 있는 값은 지운 뒤에 옛것일 수 있다.
func (s *Session) Space(id string) (total, free int64, err error) {
	var number uint32
	if n, _ := fmt.Sscanf(id, "s%X", &number); n != 1 {
		return 0, 0, Unsupported
	}
	b, err := s.MTP(opStorageInfo, []uint32{number}, 1<<16)
	if err != nil {
		return 0, 0, err
	}
	if len(b) < 22 {
		return 0, 0, Unsupported
	}
	return int64(binary.LittleEndian.Uint64(b[6:])), int64(binary.LittleEndian.Uint64(b[14:])), nil
}

// List 는 폴더(또는 저장 공간) 바로 안에 있는 것들이다. 파일이 수천 개여도 속성을 한꺼번에 받아 빠르다.
func (s *Session) List(parent string) ([]Object, error) {
	ids, err := s.children(parent)
	if err != nil {
		return nil, err
	}
	known := map[string]Object{}
	if len(ids) > 3 && !s.slow && strings.HasPrefix(parent, "o") { // 저장 공간 바로 안은 몇 개 되지 않아 하나씩 묻는다
		if known, err = s.many(parent); err != nil {
			if Gone(err) {
				return nil, err
			}
			s.slow = true // 이 휴대폰은 한꺼번에 묻는 명령을 모른다
		}
	}
	out := make([]Object, 0, len(ids))
	for _, id := range ids {
		if o, ok := known[id]; ok {
			out = append(out, o)
			continue
		}
		v, err := s.values(id)
		if err != nil {
			v.release()
			if Gone(err) || err == AccessDenied {
				return out, err
			}
			continue
		}
		o, _ := v.object(id, "")
		v.release()
		out = append(out, o)
	}
	return out, nil
}

// Alive 는 휴대폰이 아직 답하는지 본다.
func (s *Session) Alive() bool {
	_, err := s.MTP(opStorages, nil, 1<<16)
	if err == nil || Answered(err) {
		return true
	}
	if err != Unsupported && err != NotImpl { // 목록은 빠진 뒤에도 Windows 가 외워 둔 것으로 답하므로 믿을 수 없다
		return false
	}
	_, err = s.children("DEVICE")
	return err == nil
}

// Slow 는 이 휴대폰이 한꺼번에 묻는 명령을 몰라 하나씩 물었는지 본다.
func (s *Session) Slow() bool { return s.slow }

// many 는 폴더 안 모든 것의 이름, 크기, 날짜를 네 번 만에 묻는다.
func (s *Session) many(parent string) (map[string]Object, error) {
	var handle uint32
	if n, _ := fmt.Sscanf(parent, "o%X", &handle); n != 1 {
		return nil, Unsupported // 저장 공간 바로 안은 몇 개 되지 않는다
	}
	out := map[string]Object{}
	for _, code := range []uint32{propFileName, propFormat, propSize, propModified} {
		data, err := s.MTP(opPropList, []uint32{handle, 0, code, 0, 1}, 64<<20)
		if err != nil {
			return nil, err
		}
		list, ok := parseProps(data)
		if !ok {
			return nil, fmt.Errorf("속성 %04X 의 답을 알 수 없음(%d바이트)", code, len(data))
		}
		for _, p := range list {
			if p.handle == handle {
				continue
			}
			id := fmt.Sprintf("o%X", p.handle)
			o, have := out[id]
			if !have && code != propFileName {
				continue
			}
			o.ID, o.CanDelete = id, true
			switch uint32(p.code) {
			case propFileName:
				o.Name = p.text
			case propFormat:
				o.Dir = p.num == formatFolder
			case propSize:
				o.Size = int64(p.num)
			case propModified:
				o.Created = parseTime(p.text)
			}
			out[id] = o
		}
	}
	for id, o := range out { // 32비트로 답하는 휴대폰에서 4GB 를 넘으면 정확한 크기를 다시 묻는다
		if o.Name == "" || o.Size == 0xFFFFFFFF {
			delete(out, id)
		}
	}
	return out, nil
}

func (s *Session) command(id uint32, fill func(v *com) error) (*com, error) {
	in, err := create(&clsidValues, &iidValues)
	if err != nil {
		return nil, err
	}
	defer in.release()
	if _, err = in.call(27, uintptr(unsafe.Pointer(&commonCategory)), uintptr(unsafe.Pointer(&mtpGroup))); err != nil {
		return nil, err
	}
	if _, err = in.call(9, uintptr(unsafe.Pointer(&commonCommand)), uintptr(id)); err != nil {
		return nil, err
	}
	if err = fill(in); err != nil {
		return nil, err
	}
	out := &com{}
	if _, err = s.device.call(4, 0, uintptr(unsafe.Pointer(in.p)), uintptr(unsafe.Pointer(&out.p))); err != nil {
		out.release()
		return nil, err
	}
	if out.p == nil {
		return nil, Unsupported
	}
	var hr uint32
	if _, err = out.call(20, uintptr(unsafe.Pointer(&commonResult)), uintptr(unsafe.Pointer(&hr))); err == nil && int32(hr) < 0 {
		out.release()
		return nil, HRESULT(hr)
	}
	return out, nil
}

// MTP 는 자료를 받아 오는 MTP 명령을 그대로 보낸다. limit 보다 긴 답은 받지 않는다.
func (s *Session) MTP(code uint32, params []uint32, limit int) ([]byte, error) {
	list, err := create(&clsidList, &iidList)
	if err != nil {
		return nil, err
	}
	defer list.release()
	for _, p := range params {
		v := variant{vt: 19, data: uint64(p)} // VT_UI4
		if _, err = list.call(5, uintptr(unsafe.Pointer(&v))); err != nil {
			return nil, err
		}
	}
	r, err := s.command(cmdReadStart, func(v *com) error {
		if _, err := v.call(9, uintptr(unsafe.Pointer(&mtpCode)), uintptr(code)); err != nil {
			return err
		}
		_, err := v.call(33, uintptr(unsafe.Pointer(&mtpParams)), uintptr(unsafe.Pointer(list.p)))
		return err
	})
	if err != nil {
		return nil, err
	}
	context := r.text(&mtpContext)
	total, _ := r.number(&mtpTotal)
	r.release()
	if context == "" {
		return nil, Unsupported
	}
	w, err := windows.UTF16PtrFromString(context)
	if err != nil {
		return nil, err
	}
	here := func(v *com) error {
		_, err := v.call(7, uintptr(unsafe.Pointer(&mtpContext)), uintptr(unsafe.Pointer(w)))
		return err
	}
	var out []byte
	var broken error
	if total > uint64(limit) {
		broken = fmt.Errorf("MTP %04X 의 답이 너무 김(%d)", code, total)
	}
	buf := make([]byte, min(max(total, 1), 1<<20))
	for broken == nil && uint64(len(out)) < total {
		n := min(uint64(len(buf)), total-uint64(len(out)))
		r, err := s.command(cmdRead, func(v *com) error {
			if err := here(v); err != nil {
				return err
			}
			if _, err := v.call(9, uintptr(unsafe.Pointer(&mtpWant)), uintptr(n)); err != nil {
				return err
			}
			_, err := v.call(29, uintptr(unsafe.Pointer(&mtpData)), uintptr(unsafe.Pointer(&buf[0])), uintptr(n))
			return err
		})
		if err != nil {
			broken = err
			break
		}
		var data *byte
		var size uint32
		_, err = r.call(30, uintptr(unsafe.Pointer(&mtpData)), uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&size)))
		got, known := r.number(&mtpGot)
		if err == nil && data != nil {
			if !known || got > uint64(size) {
				got = uint64(size)
			}
			out = append(out, unsafe.Slice(data, got)...)
			windows.CoTaskMemFree(unsafe.Pointer(data))
		}
		r.release()
		if err != nil || got == 0 {
			broken = io.ErrUnexpectedEOF
		}
	}
	r, err = s.command(cmdReadEnd, here)
	runtime.KeepAlive(w)
	if err != nil {
		if broken == nil {
			broken = err
		}
		return out, broken
	}
	if code, ok := r.number(&mtpResponse); ok && code != responseOK && broken == nil {
		broken = Response(code)
	}
	r.release()
	return out, broken
}

// Partial 은 파일의 아무 자리나 읽는다. 동영상의 첫 장면을 볼 때 쓴다.
func (s *Session) Partial(id string, off int64, p []byte) (int, error) {
	var handle uint32
	if n, _ := fmt.Sscanf(id, "o%X", &handle); n != 1 {
		return 0, Unsupported
	}
	done := 0
	for done < len(p) {
		n := min(len(p)-done, partialMaximum)
		if n > 512 && (n+12)%512 == 0 { // 꾸러미 끝이 딱 떨어지는 길이에서 멈추는 옛 갤럭시가 있다
			n--
		}
		at := off + int64(done)
		b, err := s.MTP(opPartial64, []uint32{handle, uint32(at), uint32(at >> 32), uint32(n)}, n)
		if _, no := err.(Response); no && at < 1<<32-1 { // 안드로이드가 아니면 보통 명령으로
			b, err = s.MTP(opPartial, []uint32{handle, uint32(at), uint32(n)}, n)
		}
		if err != nil {
			return done, err
		}
		if len(b) == 0 {
			return done, io.EOF
		}
		done += copy(p[done:], b)
	}
	return done, nil
}

// Stream 은 파일 하나를 처음부터 차례로 읽는 길이다.
type Stream struct {
	s    *Session
	p    *com
	Best int // 휴대폰이 권하는 한 번 읽는 크기
}

// Stream 은 파일을 연다.
func (s *Session) Stream(id string) (*Stream, error) {
	res := &com{}
	if _, err := s.content.call(5, uintptr(unsafe.Pointer(&res.p))); err != nil {
		return nil, err
	}
	defer res.release()
	w, err := windows.UTF16PtrFromString(id)
	if err != nil {
		return nil, err
	}
	st := &Stream{s: s, p: &com{}}
	var best uint32
	if _, err = res.call(5, uintptr(unsafe.Pointer(w)), uintptr(unsafe.Pointer(&resourceDefault)), 0, uintptr(unsafe.Pointer(&best)), uintptr(unsafe.Pointer(&st.p.p))); err != nil {
		return nil, err
	}
	st.Best = int(best)
	if s.open == nil {
		s.open = map[*Stream]bool{}
	}
	s.open[st] = true
	return st, nil
}

// Read 는 이어서 읽는다. 다 읽었으면 io.EOF.
func (st *Stream) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	var n uint32
	if _, err := st.p.call(3, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&n))); err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, io.EOF
	}
	return min(int(n), len(b)), nil
}

// Jump 는 읽을 자리를 옮긴다. 못 하는 휴대폰이 많다.
func (st *Stream) Jump(off int64) error {
	var now uint64
	if _, err := st.p.call(5, uintptr(off), 0, uintptr(unsafe.Pointer(&now))); err != nil {
		return err
	}
	if now != uint64(off) {
		return Unsupported
	}
	return nil
}

// Close 는 파일을 닫는다.
func (st *Stream) Close() {
	st.p.release()
	delete(st.s.open, st)
}
