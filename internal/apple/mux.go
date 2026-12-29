// Package apple 은 USB 케이블로 연결된 아이폰의 사진 폴더를 읽는다.
//
// Apple 의 'Apple 기기' 앱(또는 iTunes)이 PC 에 켜 두는 창구(127.0.0.1:27015)에 말을 걸면
// 아이폰의 관리 창구(lockdown) → 파일 창구(AFC) 순서로 이어진다. 모두 이 PC 와 케이블 안에서만 오간다.
// 같은 방식을 쓰는 컷박스가 실제 아이폰과 통신한 규격을 그대로 따랐다.
package apple

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"howett.net/plist"
)

// Code 는 화면에서 무엇을 안내할지 고르는 데 쓰는 짧은 까닭이다.
type Code string

const (
	NoService Code = "NoService" // 이 PC 에 Apple 창구가 없다
	NotPaired Code = "NotPaired" // 아이폰에서 아직 '신뢰'를 누르지 않았다
	Locked    Code = "Locked"    // 아이폰이 잠겨 있다
	Unplugged Code = "Unplugged" // 케이블이 빠졌거나 끊겼다
	Refused   Code = "Refused"   // 아이폰이 거절했다
	Broken    Code = "Broken"    // 약속과 다른 응답
)

// Error 는 아이폰과 이야기하다 생긴 오류다.
type Error struct {
	Code   Code
	Detail string
	Err    error
}

func (e *Error) Error() string {
	s := string(e.Code)
	if e.Detail != "" {
		s += " " + e.Detail
	}
	if e.Err != nil {
		s += ": " + e.Err.Error()
	}
	return s
}

func (e *Error) Unwrap() error { return e.Err }

// CodeOf 는 오류의 까닭을 꺼낸다. 모르는 오류면 빈 글이다.
func CodeOf(err error) Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func fail(code Code, err error, format string, args ...any) error {
	return &Error{Code: code, Detail: fmt.Sprintf(format, args...), Err: err}
}

// Address 는 Apple 창구의 자리다. 시험할 때는 환경 변수로 가짜 아이폰을 가리킨다.
func Address() string {
	if v := os.Getenv("USBMUXD_SOCKET_ADDRESS"); strings.Contains(v, ":") {
		return v
	}
	return "127.0.0.1:27015"
}

func dial() (net.Conn, error) {
	c, err := net.DialTimeout("tcp", Address(), 1500*time.Millisecond) // 같은 PC 안이라 있으면 바로 붙는다
	if err != nil {
		return nil, fail(NoService, err, "")
	}
	if t, ok := c.(*net.TCPConn); ok {
		_ = t.SetNoDelay(true)
		_ = t.SetReadBuffer(1 << 20)
	}
	return c, nil
}

// ServiceRunning 은 Apple 창구가 열려 있는지 본다.
func ServiceRunning() bool {
	c, err := dial()
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func muxAsk(c net.Conn, message map[string]any, out any) error {
	message["ClientVersionString"], message["ProgName"], message["kLibUSBMuxVersion"] = "MoveBox", "MoveBox", 3
	body, err := plist.Marshal(message, plist.XMLFormat)
	if err != nil {
		return err
	}
	packet := make([]byte, 16+len(body))
	binary.LittleEndian.PutUint32(packet[0:], uint32(len(packet)))
	binary.LittleEndian.PutUint32(packet[4:], 1)
	binary.LittleEndian.PutUint32(packet[8:], 8)
	binary.LittleEndian.PutUint32(packet[12:], 1)
	copy(packet[16:], body)
	_ = c.SetDeadline(time.Now().Add(15 * time.Second))
	defer c.SetDeadline(time.Time{})
	if _, err = c.Write(packet); err != nil {
		return fail(NoService, err, "")
	}
	head := make([]byte, 16)
	if _, err = io.ReadFull(c, head); err != nil {
		return fail(NoService, err, "")
	}
	size := binary.LittleEndian.Uint32(head)
	if size < 16 || size > 64<<20 {
		return fail(Broken, nil, "창구 응답 크기 %d", size)
	}
	reply := make([]byte, size-16)
	if _, err = io.ReadFull(c, reply); err != nil {
		return fail(NoService, err, "")
	}
	if _, err = plist.Unmarshal(reply, out); err != nil {
		return fail(Broken, err, "창구 응답")
	}
	return nil
}

// Device 는 케이블로 연결된 아이폰(아이패드) 하나다.
type Device struct {
	ID   int
	UDID string
}

// Devices 는 케이블로 연결된 기기들을 돌려준다. 와이파이로만 보이는 기기는 느려서 뺀다.
func Devices() ([]Device, error) {
	c, err := dial()
	if err != nil {
		return nil, err
	}
	defer c.Close()
	var reply struct {
		DeviceList []struct {
			DeviceID   int
			Properties struct {
				ConnectionType string
				DeviceID       int
				SerialNumber   string
			}
		}
	}
	if err = muxAsk(c, map[string]any{"MessageType": "ListDevices"}, &reply); err != nil {
		return nil, err
	}
	var out []Device
	for _, d := range reply.DeviceList {
		p := d.Properties
		if p.SerialNumber == "" || (p.ConnectionType != "" && p.ConnectionType != "USB") {
			continue
		}
		id := p.DeviceID
		if id == 0 {
			id = d.DeviceID
		}
		out = append(out, Device{ID: id, UDID: p.SerialNumber})
	}
	return out, nil
}

// pairRecord 는 아이폰에서 '이 컴퓨터를 신뢰'를 누를 때 만들어진 열쇠다.
type pairRecord struct {
	HostID          string
	SystemBUID      string
	HostCertificate []byte
	HostPrivateKey  []byte
	EscrowBag       []byte
}

func readPair(udid string) (*pairRecord, error) {
	c, err := dial()
	if err != nil {
		return nil, err
	}
	defer c.Close()
	var reply struct{ PairRecordData []byte }
	if err = muxAsk(c, map[string]any{"MessageType": "ReadPairRecord", "PairRecordID": udid}, &reply); err != nil {
		return nil, err
	}
	data := reply.PairRecordData
	if len(data) == 0 {
		root := os.Getenv("ProgramData")
		if root == "" {
			root = `C:\ProgramData`
		}
		if data, err = os.ReadFile(filepath.Join(root, "Apple", "Lockdown", udid+".plist")); err != nil {
			return nil, fail(NotPaired, nil, "")
		}
	}
	var pair pairRecord
	if _, err = plist.Unmarshal(data, &pair); err != nil || pair.HostID == "" || len(pair.HostPrivateKey) == 0 {
		return nil, fail(NotPaired, err, "열쇠를 읽지 못함")
	}
	return &pair, nil
}

// connect 는 아이폰 안의 창구 하나에 연결한다.
func connect(device, port int) (net.Conn, error) {
	c, err := dial()
	if err != nil {
		return nil, err
	}
	var reply struct{ Number int }
	swapped := (port&0xFF)<<8 | port>>8&0xFF
	if err = muxAsk(c, map[string]any{"MessageType": "Connect", "DeviceID": device, "PortNumber": swapped}, &reply); err != nil {
		c.Close()
		return nil, err
	}
	switch reply.Number {
	case 0:
		return c, nil
	case 2:
		c.Close()
		return nil, fail(Unplugged, nil, "")
	default:
		c.Close()
		return nil, fail(Refused, nil, "창구 %d 결과 %d", port, reply.Number)
	}
}
