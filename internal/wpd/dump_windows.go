//go:build windows

package wpd

import (
	"encoding/binary"
	"fmt"
	"io"
	"slices"
	"unicode/utf16"
)

// Rooms 는 장치 안에 보이는 폴더의 수다. 잠겨 있으면 저장 공간이 비어 보인다.
func (s *Session) Rooms() (n int) {
	tops, _ := s.children("DEVICE")
	for _, t := range tops {
		in, _ := s.children(t)
		n += len(in)
	}
	return n
}

// Dump 는 Windows 에 보이는 것을 숨은 것까지 모두 적는다. 읽기만 한다.
func (s *Session) Dump(w io.Writer) {
	seen := map[string]bool{}
	var folders []string
	var visit func(id, where string, level int)
	visit = func(id, where string, level int) {
		ids, err := s.children(id)
		if err != nil {
			fmt.Fprintf(w, "!! %s 안을 볼 수 없음 %v\n", id, err)
		}
		for _, child := range ids {
			seen[child] = true
			v, err := s.values(child)
			if err != nil {
				fmt.Fprintf(w, "!! %s %s 속성 오류 %v\n", where, child, err)
				v.release()
				continue
			}
			x, kind := v.object(child, where)
			day := func(k *key) string {
				if t := v.date(k); !t.IsZero() {
					return t.Format("060102 150405")
				}
				return "-"
			}
			fmt.Fprintf(w, "%s|%s|%s|%d|찍음 %s|만듦 %s|고침 %s|%v|%x\n", child, where, x.Name, x.Size, day(&objectAuthored), day(&objectCreated), day(&objectModified), x.CanDelete, kind.Data1)
			v.release()
			if level < 6 && (x.Dir || level == 0) {
				folders = append(folders, child)
				visit(child, x.Name, level+1)
			}
		}
	}
	fmt.Fprintln(w, "#### Windows 에 보이는 것")
	visit("DEVICE", "", 0)

	fmt.Fprintln(w, "#### 휴대폰에 바로 물음")
	raw := func(code uint32, params ...uint32) []byte {
		b, err := s.MTP(code, params, 16<<20)
		if err != nil {
			fmt.Fprintf(w, "%04X %X → %v\n", code, params, err)
		}
		return b
	}
	info := raw(0x1001)
	fmt.Fprintf(w, "장치 정보 %d %x\n", len(info), info[:min(len(info), 1200)])
	list := func(b []byte) (out []uint32) {
		if len(b) < 4 {
			return nil
		}
		for i := 4; i+4 <= len(b) && len(out) < int(binary.LittleEndian.Uint32(b)); i += 4 {
			out = append(out, binary.LittleEndian.Uint32(b[i:]))
		}
		return out
	}
	stores := list(raw(0x1004))
	fmt.Fprintf(w, "저장 공간 %X\n", stores)
	for _, st := range append(stores, 0xFFFFFFFF) {
		all := list(raw(0x1007, st, 0, 0))
		fmt.Fprintf(w, "%X 의 번호 %d개\n", st, len(all))
		hidden := 0
		for _, h := range all {
			if seen[fmt.Sprintf("o%X", h)] || seen[fmt.Sprintf("o%x", h)] {
				continue
			}
			if hidden++; hidden > 400 {
				continue
			}
			b := raw(0x1008, h)
			fmt.Fprintf(w, "숨은 것 %X %s\n", h, objectInfo(b))
		}
		fmt.Fprintf(w, "숨은 것 %d개\n", hidden)
		if len(all) > 0 {
			for _, h := range all[:min(len(all), 6)] {
				fmt.Fprintf(w, "보기 %X %s\n", h, objectInfo(raw(0x1008, h)))
			}
			break
		}
	}
	for _, f := range folders {
		var h uint32
		if n, _ := fmt.Sscanf(f, "o%X", &h); n != 1 {
			continue
		}
		in := list(raw(0x1007, 0xFFFFFFFF, 0, h))
		missing := slices.DeleteFunc(slices.Clone(in), func(x uint32) bool { return seen[fmt.Sprintf("o%X", x)] || seen[fmt.Sprintf("o%x", x)] })
		fmt.Fprintf(w, "폴더 %s 안의 번호 %d개, Windows 가 모르는 것 %X\n", f, len(in), missing[:min(len(missing), 60)])
	}
}

// objectInfo 는 휴대폰이 말한 파일 정보(PTP ObjectInfo)를 풀어 쓴다.
func objectInfo(b []byte) string {
	if len(b) < 53 {
		return fmt.Sprintf("%x", b)
	}
	u := binary.LittleEndian
	at := 52
	text := func() string {
		if at >= len(b) {
			return ""
		}
		n := int(b[at])
		at++
		var s []uint16
		for i := 0; i < n && at+2 <= len(b); i++ {
			s = append(s, u.Uint16(b[at:]))
			at += 2
		}
		for len(s) > 0 && s[len(s)-1] == 0 {
			s = s[:len(s)-1]
		}
		return string(utf16.Decode(s))
	}
	return fmt.Sprintf("형식 %04X 보호 %04X 크기 %d 작은사진 %d 부모 %X 묶음 %04X 순서 %d 이름 %q 찍음 %s 고침 %s 말 %q", u.Uint16(b[4:]), u.Uint16(b[6:]), u.Uint32(b[8:]), u.Uint32(b[14:]), u.Uint32(b[38:]), u.Uint16(b[42:]), u.Uint32(b[48:]), text(), text(), text(), text())
}
