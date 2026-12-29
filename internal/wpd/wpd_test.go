package wpd

import (
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

// 진짜 아이폰(iOS 26)이 보낸 꼬리표의 모양이다. 고유 번호와 자리는 지어냈다.
func TestTag(t *testing.T) {
	for words, want := range map[string]Tag{
		"CFN^IMG_0001.MOV&FPRINT^AbCd0123+EfGh4567IjKl8&D^12.99&RUUID^1b2c3d4e-0000-4000-8000-1234567890ab/L0/001&G^+0.0,+0.0,+0.0&ON^IMG_0001.MOV": {"1B2C3D4E-0000-4000-8000-1234567890AB", "IMG_0001.MOV"},
		"FPRINT^AbCd0123&D^0&RUUID^1B2C3D4E-0000-4000-8000-1234567890AB/L0/001&G^+0.0,+0.0,+0.0&ON^FullSizeRender.mov":                              {"1B2C3D4E-0000-4000-8000-1234567890AB", "FullSizeRender.mov"},
		"CFN^바다 & 하늘.jpg&RUUID^AAAA/L0/001&ON^바다 & 하늘.jpg":                                                                                          {"AAAA", "바다 & 하늘.jpg"},
		"RUUID^AAAA": {"AAAA", ""},
		"":           {},
		"여름 여행":      {},
	} {
		if got := parseTag(words); got != want {
			t.Errorf("%q → %+v", words, got)
		}
	}
	text := func(s string) []byte {
		u := append(utf16.Encode([]rune(s)), 0)
		b := []byte{byte(len(u))}
		for _, c := range u {
			b = binary.LittleEndian.AppendUint16(b, c)
		}
		return b
	}
	b := make([]byte, 52)
	for _, s := range []string{"IJKL9012.AAE", "20250801T102030.0", "20250801T102030.0", "RUUID^AAAA/L0/001&ON^Adjustments.plist"} {
		b = append(b, text(s)...)
	}
	name, words, ok := parseInfo(b)
	if !ok || name != "IJKL9012.AAE" || parseTag(words) != (Tag{"AAAA", "Adjustments.plist"}) {
		t.Errorf("%q %q %v", name, words, ok)
	}
	for i := range b { // 어디서 끊겨도 멈추지 않는다
		parseInfo(b[:i])
	}
}
