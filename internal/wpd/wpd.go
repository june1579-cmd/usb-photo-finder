// Package wpd 는 Windows 의 '휴대용 장치' 기능으로 휴대폰과 이야기한다.
//
// 안드로이드 휴대폰은 목록 읽기부터 지우기까지 모두 이 길을 쓴다. 휴대폰에 앱을 깔 필요가 없다.
// 아이폰은 지울 때만 쓴다. 파일 창구(AFC)로 사진 파일을 직접 지우면 사진 앱에 빈 칸이 남지만, 탐색기가 쓰는 이 길로 지우면
// 아이폰이 스스로 사진 앱에서 함께 지운다. iCloud 사진이 켜져 있으면 아이폰이 허락하지 않는다.
// 어느 쪽이든 지운 것은 휴대폰의 휴지통에 남지 않는다.
package wpd

import (
	"encoding/binary"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"
)

// Device 는 Windows 에 보이는 휴대폰 하나다.
type Device struct {
	ID    string
	Name  string // 사용자가 붙인 이름이나 기종 이름
	Maker string
	Apple bool
}

// Details 는 연 뒤에 알 수 있는 것들이다.
type Details struct {
	Name, Model, Maker, Version, Serial, Protocol string
}

// Storage 는 휴대폰의 저장 공간(내부 저장소, SD 카드) 하나다.
type Storage struct {
	ID          string
	Name        string
	Removable   bool
	Total, Free int64
}

// Object 는 휴대폰이 Windows 에 보여 주는 파일이나 폴더 하나다.
type Object struct {
	ID        string
	Folder    string
	Name      string
	Size      int64
	Created   time.Time // 찍은 곳의 시계로 본 시각(UTC 로 적어 둔다)
	CanDelete bool
	Dir       bool
	Tag       Tag
}

// Tag 는 아이폰이 파일마다 붙여 보내는 꼬리표다. 받은 사진은 Windows 에 이름도 날짜도 다르게 보이고, 편집본과 편집 기록까지
// 저마다 다른 이름(ABCD1234.MP4, EFGHE5678.MOV, IJKL9012.AAE)이지만, 꼬리표를 보면 어느 사진의 어떤 파일인지 틀림없이 알 수 있다.
type Tag struct {
	Asset string // 사진의 고유 번호. 사진 앱 목록의 ZUUID 와 같다
	File  string // 아이폰 안에서의 파일 이름(IMG_0001.MOV, FullSizeRender.mov, Adjustments.plist)
}

// parseTag 는 꼬리표를 푼다: CFN^IMG_0001.MOV&FPRINT^…&D^12.9&RUUID^1B2C3D4E-…/L0/001&G^+0.0,+0.0,+0&ON^IMG_0001.MOV
func parseTag(s string) (t Tag) {
	if i := strings.LastIndex(s, "&ON^"); i >= 0 { // 이름에는 & 가 들어 있을 수 있어 맨 뒤의 것을 따로 떼어 낸다
		s, t.File = s[:i], strings.TrimSpace(s[i+4:])
	}
	for _, part := range strings.Split(s, "&") {
		if k, v, ok := strings.Cut(part, "^"); ok && k == "RUUID" {
			v, _, _ = strings.Cut(v, "/")
			t.Asset = strings.ToUpper(strings.TrimSpace(v))
		}
	}
	return t
}

// parseInfo 는 파일 정보(PTP ObjectInfo)에서 이름과 꼬리표를 꺼낸다.
func parseInfo(b []byte) (name, words string, ok bool) {
	if len(b) < 53 {
		return "", "", false
	}
	b = b[52:]
	var text [4]string // 이름, 찍은 시각, 고친 시각, 꼬리표
	for i := range text {
		if len(b) == 0 {
			break
		}
		n := 1 + int(b[0])*2
		if len(b) < n {
			return "", "", false
		}
		text[i], b = text16(b[1:n]), b[n:]
	}
	return text[0], text[3], true
}

// HRESULT 는 Windows 가 돌려준 오류 번호다.
type HRESULT uint32

func (h HRESULT) Error() string { return fmt.Sprintf("0x%08X", uint32(h)) }

const (
	AccessDenied HRESULT = 0x80070005
	NotFound     HRESULT = 0x80070490
	FileNotFound HRESULT = 0x80070002
	Busy         HRESULT = 0x800700AA
	DeviceGone   HRESULT = 0x8007001F // 작동하지 않는 장치
	NotConnected HRESULT = 0x8007048F // 연결되지 않은 장치
	NoDevice     HRESULT = 0x80070037 // 더 이상 쓸 수 없는 자원
	Vanished     HRESULT = 0x800701B1 // 없는 장치. 파일을 읽는 도중에 케이블을 뽑으면 이것이 온다
	Aborted      HRESULT = 0x800703E3 // 하던 일이 취소됨. 파일을 여는 도중에 뽑으면 이것이 온다
	SemTimeout   HRESULT = 0x80070079 // 답이 없음
	Unsupported  HRESULT = 0x80070032
	NotImpl      HRESULT = 0x80004001
	NoObject     HRESULT = 0x80042009 // MTP 답 2009: 그 번호의 파일이 없다. MTP 답은 0x8004 뒤에 붙어 온다
	MTPBusy      HRESULT = 0x80042019
	MTPDenied    HRESULT = 0x8004200F
	NotOpen      HRESULT = 0x802A0002 // 꽂힌 채로 Windows 가 장치를 다시 켰을 때
)

// Lost 는 휴대폰이 빠진 것이 분명한 오류인지 본다.
func Lost(err error) bool {
	h, ok := err.(HRESULT)
	return ok && (h == DeviceGone || h == NotConnected || h == NoDevice || h == Vanished || h == NotOpen)
}

// Gone 은 휴대폰과의 연결이 끊겨서 난 오류인지 본다. 답이 없어 그만둔 것도 넣는다.
func Gone(err error) bool {
	h, ok := err.(HRESULT)
	return Lost(err) || ok && (h == SemTimeout || h == Aborted || h == 0x80070016 || h == 0x80070015)
}

// Answered 는 휴대폰이 그렇게 답해서 난 오류인지 본다. 그렇다면 연결은 살아 있다. MTP 답은 0x8004 뒤에 붙어 온다.
func Answered(err error) bool {
	h, ok := err.(HRESULT)
	_, yes := err.(Response)
	return yes || ok && h>>16 == 0x8004 && h&0xFFFF >= 0x2000
}

// Response 는 휴대폰이 거절한 MTP 답 번호다.
type Response uint16

func (r Response) Error() string { return fmt.Sprintf("MTP 답 0x%04X", uint16(r)) }

// MTP 명령과 속성 번호
const (
	opStorages     = 0x1004
	opStorageInfo  = 0x1005
	opObjectInfo   = 0x1008
	opGetThumb     = 0x100A
	opPartial      = 0x101B
	opPropList     = 0x9805
	opPartial64    = 0x95C1 // 안드로이드에만 있다. 4GB 가 넘는 자리도 읽는다
	responseOK     = 0x2001
	propFormat     = 0xDC02
	propSize       = 0xDC04
	propFileName   = 0xDC07
	propModified   = 0xDC09
	formatFolder   = 0x3001
	allObjects     = 0xFFFFFFFF
	partialMaximum = 1 << 20
)

// prop 은 MTP 속성 하나다.
type prop struct {
	handle uint32
	code   uint16
	num    uint64
	text   string
}

// parseProps 는 GetObjectPropList 의 답을 푼다.
func parseProps(b []byte) (out []prop, ok bool) {
	if len(b) < 4 {
		return nil, false
	}
	n := int(binary.LittleEndian.Uint32(b))
	b = b[4:]
	if n < 0 || n > len(b)/8+1 {
		return nil, false
	}
	out = make([]prop, 0, n)
	for range n {
		if len(b) < 8 {
			return nil, false
		}
		p := prop{handle: binary.LittleEndian.Uint32(b), code: binary.LittleEndian.Uint16(b[4:])}
		kind := binary.LittleEndian.Uint16(b[6:])
		b = b[8:]
		size := 0
		switch kind {
		case 1, 2:
			size = 1
		case 3, 4:
			size = 2
		case 5, 6:
			size = 4
		case 7, 8:
			size = 8
		case 9, 10:
			size = 16
		case 0xFFFF:
			if len(b) < 1 || len(b) < 1+int(b[0])*2 {
				return nil, false
			}
			p.text, size = text16(b[1:1+int(b[0])*2]), 1+int(b[0])*2
		default: // 배열
			width := map[uint16]int{0x4001: 1, 0x4002: 1, 0x4003: 2, 0x4004: 2, 0x4005: 4, 0x4006: 4, 0x4007: 8, 0x4008: 8}[kind]
			if width == 0 || len(b) < 4 {
				return nil, false
			}
			size = 4 + int(binary.LittleEndian.Uint32(b))*width
		}
		if size < 0 || len(b) < size {
			return nil, false
		}
		if kind < 9 {
			for i := size - 1; i >= 0; i-- {
				p.num = p.num<<8 | uint64(b[i])
			}
		}
		b = b[size:]
		out = append(out, p)
	}
	return out, true
}

func text16(b []byte) string {
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		if c := binary.LittleEndian.Uint16(b[i:]); c != 0 {
			u = append(u, c)
		}
	}
	return string(utf16.Decode(u))
}

// parseTime 은 MTP 의 시각(20261229T113000, 뒤에 .0 이나 Z, +0900 이 붙기도 한다)을 휴대폰 시계로 본 시각으로 읽는다.
func parseTime(s string) time.Time {
	if len(s) < 15 {
		return time.Time{}
	}
	t, err := time.Parse("20060102T150405", s[:15])
	if err != nil || t.Year() < 1980 {
		return time.Time{}
	}
	if strings.HasSuffix(s, "Z") { // 세계 표준시로 적은 것은 이 PC 의 시간대로 바꾼다
		l := t.In(time.Local)
		t = time.Date(l.Year(), l.Month(), l.Day(), l.Hour(), l.Minute(), l.Second(), 0, time.UTC)
	}
	return t
}
