// Package fakephone 은 시험용 가짜 아이폰이다. 폴더 하나를 아이폰의 사진 저장소처럼 내놓는다.
// Apple 창구(usbmux) → 관리 창구(lockdown) → 파일 창구(AFC)를 흉내 낸다.
// 진짜 규격대로인지는 따로 만들어진 도구(libimobiledevice, pymobiledevice3)로 접속해 확인한다.
package fakephone

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	mrand "math/rand"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"howett.net/plist"
)

const UDID = "00008110-000A11223344801E"

// Phone 은 가짜 아이폰 하나다. 밖으로 드러난 값은 켜져 있는 동안에도 바꿀 수 있다(Set 으로).
type Phone struct {
	Root string // 아이폰의 Media 폴더 노릇을 할 자리

	mu        sync.Mutex
	Name      string
	Version   string // iOS 판
	Plugged   bool
	Trusted   bool
	IsLocked  bool
	NoReadAt  bool          // 자리 지정 읽기를 모르는 옛 iOS
	NoHash    bool          // 검사값 계산을 모르는 iOS
	NoData    bool          // PhotoData 폴더를 안 보여 주는 iOS
	Shuffle   bool          // 답을 순서대로 주지 않는다
	Rate      int64         // 초당 바이트. 0 이면 빠르게
	Latency   time.Duration // 요청마다 걸리는 시간
	CutAfter  int64         // 이만큼 보내면 케이블이 빠진 것처럼 끊는다(한 번)
	Corrupt   string        // 이 이름이 든 파일을 처음 읽을 때 한 바이트를 틀리게 보낸다(한 번)
	Total     int64
	Free      int64
	Purgeable int64                // iOS 가 스스로 비울 수 있는 자리. 음수면 저장 공간을 답하지 않는 옛 iOS
	Births    map[string]time.Time // 만든 시각(없으면 고친 시각과 같다)
	Sent      int64
	MaxFlight int64 // 동시에 처리하던 요청의 최댓값

	Wireless bool           // Wi-Fi 연결을 받는지
	Apps     map[int]string // 앱이 연 창구 → 이 PC 안의 자리. 케이블로 온 연결을 그리로 잇는다
	Backup   BackupPlan     // 전체 백업을 어떻게 할지

	Programs      map[string]Program // 설치된 앱들. nil 이면 무브박스 하나
	Permits       [][]byte           // 들어 있는 앱 사용 허가들
	RefusePermit  int64              // 0 이 아니면 새 허가를 이 번호로 물리친다
	RefuseInstall string             // 빈 글이 아니면 앱 설치를 이 말로 물리친다

	flight   int64
	heard    map[net.Conn]map[string]bool // 알림을 듣는 연결들
	cert     []byte
	key      []byte
	tls      *tls.Config
	pair     map[string]any
	ports    map[int]string
	listener net.Listener
	conns    map[net.Conn]bool
	Requests map[uint64]int64
}

// Start 는 가짜 아이폰을 켠다.
func Start(root, addr string) (*Phone, error) {
	p := &Phone{Root: root, Name: "바다의 iPhone", Version: "27.1", Plugged: true, Trusted: true, Total: 256 << 30, Free: 9 << 30,
		Births: map[string]time.Time{}, ports: map[int]string{}, conns: map[net.Conn]bool{}, Requests: map[uint64]int64{}}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	t := &x509.Certificate{SerialNumber: big.NewInt(0), Subject: pkix.Name{}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment, IsCA: true, BasicConstraintsValid: true}
	t.SerialNumber = big.NewInt(1)
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	p.cert = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	p.key = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	p.tls = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, ClientAuth: tls.RequireAnyClientCert,
		MinVersion: tls.VersionTLS10,
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error { // 진짜처럼 신뢰할 때 나눈 열쇠만 받는다
			if len(raw) == 0 || !bytes.Equal(raw[0], der) {
				return errors.New("모르는 PC")
			}
			return nil
		}}
	p.pair = map[string]any{"HostID": "11111111-2222-3333-4444-555555555555", "SystemBUID": "AAAAAAAA-BBBB-CCCC-DDDD-EEEEEEEEEEEE",
		"HostCertificate": p.cert, "HostPrivateKey": p.key, "DeviceCertificate": p.cert, "RootCertificate": p.cert, "RootPrivateKey": p.key,
		"EscrowBag": []byte("escrow"), "WiFiMACAddress": "aa:bb:cc:dd:ee:ff"}
	if p.listener, err = net.Listen("tcp", addr); err != nil {
		return nil, err
	}
	go func() {
		for {
			c, err := p.listener.Accept()
			if err != nil {
				return
			}
			p.mu.Lock()
			p.conns[c] = true
			p.mu.Unlock()
			go func() {
				_ = p.mux(c)
				c.Close()
				p.mu.Lock()
				delete(p.conns, c)
				p.mu.Unlock()
			}()
		}
	}()
	return p, nil
}

// Address 는 USBMUXD_SOCKET_ADDRESS 에 넣을 자리다.
func (p *Phone) Address() string { return p.listener.Addr().String() }

// Set 은 켜져 있는 동안 상태를 바꾼다.
func (p *Phone) Set(f func(*Phone)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f(p)
}

// Unplug 는 케이블을 뺀다.
func (p *Phone) Unplug() {
	p.mu.Lock()
	p.Plugged = false
	all := p.conns
	p.conns = map[net.Conn]bool{}
	p.mu.Unlock()
	for c := range all {
		c.Close()
	}
}

func (p *Phone) Close() { p.listener.Close(); p.Unplug() }

func get[T any](p *Phone, f func(*Phone) T) T {
	p.mu.Lock()
	defer p.mu.Unlock()
	return f(p)
}

func (p *Phone) mux(c net.Conn) error {
	say := func(tag uint32, m any) error {
		body, err := plist.Marshal(m, plist.XMLFormat)
		if err != nil {
			return err
		}
		h := make([]byte, 16)
		for i, v := range []uint32{uint32(16 + len(body)), 1, 8, tag} {
			binary.LittleEndian.PutUint32(h[i*4:], v)
		}
		_, err = c.Write(append(h, body...))
		return err
	}
	attached := map[string]any{"DeviceID": 7, "MessageType": "Attached", "Properties": map[string]any{
		"ConnectionType": "USB", "DeviceID": 7, "LocationID": 1, "ProductID": 0x12A8, "SerialNumber": UDID, "ConnectionSpeed": 480000000}}
	for {
		h := make([]byte, 16)
		if _, err := io.ReadFull(c, h); err != nil {
			return err
		}
		size, version, kind, tag := binary.LittleEndian.Uint32(h), binary.LittleEndian.Uint32(h[4:]), binary.LittleEndian.Uint32(h[8:]), binary.LittleEndian.Uint32(h[12:])
		if version != 1 || kind != 8 || size < 16 {
			return fmt.Errorf("mux 머리 %d %d", version, kind)
		}
		body := make([]byte, size-16)
		if _, err := io.ReadFull(c, body); err != nil {
			return err
		}
		var m struct {
			MessageType, PairRecordID string
			DeviceID, PortNumber      int
		}
		if _, err := plist.Unmarshal(body, &m); err != nil {
			return err
		}
		plugged := get(p, func(p *Phone) bool { return p.Plugged })
		result := func(n int) error { return say(tag, map[string]any{"MessageType": "Result", "Number": n}) }
		var err error
		switch m.MessageType {
		case "ListDevices":
			list := []any{}
			if plugged {
				list = append(list, attached)
			}
			err = say(tag, map[string]any{"DeviceList": list})
		case "Listen":
			if err = result(0); err == nil && plugged {
				err = say(0, attached)
			}
		case "ReadBUID":
			err = say(tag, map[string]any{"BUID": p.pair["SystemBUID"]})
		case "ReadPairRecord":
			if get(p, func(p *Phone) bool { return p.Trusted }) && m.PairRecordID == UDID {
				data, _ := plist.Marshal(p.pair, plist.XMLFormat)
				err = say(tag, map[string]any{"PairRecordData": data})
			} else {
				err = result(2)
			}
		case "Connect":
			port := (m.PortNumber&0xFF)<<8 | m.PortNumber>>8&0xFF
			service := get(p, func(p *Phone) string { return p.ports[port] })
			app := get(p, func(p *Phone) string { return p.Apps[port] })
			if port == 62078 {
				service = "lockdown"
			}
			switch {
			case !plugged || m.DeviceID != 7:
				err = result(2)
			case app != "":
				far, e := net.DialTimeout("tcp", app, time.Second)
				if e != nil {
					err = result(3)
					break
				}
				defer far.Close()
				if err = result(0); err != nil {
					return err
				}
				go func() { _, _ = io.Copy(far, c); far.Close() }()
				_, err = io.Copy(c, far)
				return err
			case service == "":
				err = result(3)
			default:
				if err = result(0); err != nil {
					return err
				}
				if service == "lockdown" {
					return p.lockdown(c, false)
				}
				t := tls.Server(c, p.tls)
				if err = t.Handshake(); err != nil {
					return err
				}
				return p.serve(service, t)
			}
		case "Take": // 진짜에는 없는 말. 시험용 도우미(signer.go)가 앱을 넣을 때 쓴다
			r := map[string]any{"MessageType": "Result", "Number": 0}
			if why := get(p, func(p *Phone) string { return p.RefuseInstall }); !plugged {
				r["Number"], r["Why"] = 2, "케이블로 꽂혀 있지 않음"
			} else if why != "" {
				r["Number"], r["Why"] = 1, why
			} else if e := p.take(m.PairRecordID); e != nil {
				r["Number"], r["Why"] = 1, e.Error()
			}
			err = say(tag, r)
		default:
			err = result(1)
		}
		if err != nil {
			return err
		}
	}
}

func (p *Phone) lockdown(c net.Conn, air bool) error {
	session := false
	for {
		var n [4]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			return err
		}
		body := make([]byte, binary.BigEndian.Uint32(n[:]))
		if _, err := io.ReadFull(c, body); err != nil {
			return err
		}
		var m struct {
			Request, Key, Domain, HostID, Service string
			EscrowBag                             []byte
		}
		if _, err := plist.Unmarshal(body, &m); err != nil {
			return err
		}
		r := map[string]any{"Request": m.Request}
		secure := false
		switch m.Request {
		case "QueryType":
			r["Type"] = "com.apple.mobile.lockdown"
		case "GetValue":
			values := map[string]any{"DeviceName": get(p, func(p *Phone) string { return p.Name }), "ProductVersion": get(p, func(p *Phone) string { return p.Version }), "ProductType": "iPhone14,2",
				"DeviceClass": "iPhone", "UniqueDeviceID": UDID, "BuildVersion": "25B77", "ProductName": "iPhone OS", "SerialNumber": "F2LTEST", "PhoneNumber": "+82 10-0000-0000"}
			if m.Domain == "com.apple.disk_usage" {
				p.Set(func(p *Phone) {
					if p.Purgeable < 0 {
						r["Error"] = "MissingValue"
						return
					}
					r["Domain"], r["Value"] = m.Domain, map[string]any{"TotalDiskCapacity": p.Total, "TotalDataCapacity": p.Total - 12e9, "TotalDataAvailable": p.Total - 30e9, // 진짜 아이폰(iOS 26)도 남은 자리와 상관없는 값을 답한다
						"AmountDataAvailable": p.Free - 200<<20, "AmountRestoreAvailable": p.Free + p.Purgeable, "CalculateDiskUsage": "OkilyDokily", "NANDInfo": []byte{1, 0, 0, 0}}
				})
			} else if m.Domain == "com.apple.mobile.wireless_lockdown" {
				r["Key"], r["Value"] = m.Key, get(p, func(p *Phone) bool { return p.Wireless })
			} else if m.Domain != "" {
				r["Error"] = "MissingValue"
			} else if m.Key == "" {
				r["Value"] = values
			} else if v, ok := values[m.Key]; ok {
				r["Key"], r["Value"] = m.Key, v
			} else {
				r["Error"] = "MissingValue"
			}
		case "StartSession":
			if m.HostID != p.pair["HostID"] {
				r["Error"] = "InvalidHostID"
			} else {
				r["SessionID"], r["EnableSessionSSL"] = "S1", true
				secure = true
			}
		case "StartService":
			switch {
			case !session:
				r["Error"] = "SessionInactive"
			case get(p, func(p *Phone) bool { return p.IsLocked }) && len(m.EscrowBag) == 0:
				r["Error"] = "PasswordProtected"
			case !known[m.Service]:
				r["Error"] = "InvalidService"
			case air:
				port, err := p.open(m.Service)
				if err != nil {
					return err
				}
				r["Service"], r["Port"], r["EnableServiceSSL"] = m.Service, port, true
			default:
				p.Set(func(p *Phone) {
					port := 49152 + len(p.ports)%16000
					p.ports[port] = m.Service
					r["Service"], r["Port"], r["EnableServiceSSL"] = m.Service, port, true
				})
			}
		case "SetValue":
			if m.Domain != "com.apple.mobile.wireless_lockdown" || !session {
				r["Error"] = "SetProhibited"
			} else {
				p.Set(func(p *Phone) { p.Wireless = true })
			}
		case "StopSession", "ValidatePair":
		default:
			r["Error"] = "InvalidRequest"
		}
		out, err := plist.Marshal(r, plist.XMLFormat)
		if err != nil {
			return err
		}
		if _, err = c.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(out))), out...)); err != nil {
			return err
		}
		if secure {
			t := tls.Server(c, p.tls)
			if err = t.Handshake(); err != nil {
				return err
			}
			c, session = t, true
		}
	}
}

func (p *Phone) afc(c net.Conn) error {
	var wmu sync.Mutex
	files := map[uint64]*os.File{}
	flips := map[uint64]bool{}
	var fmu sync.Mutex
	next := uint64(1)
	defer func() {
		fmu.Lock()
		for _, f := range files {
			f.Close()
		}
		fmu.Unlock()
	}()
	reply := func(n, op uint64, head, data []byte) error {
		h := make([]byte, 40, 40+len(head)+len(data))
		copy(h, "CFA6LPAA")
		binary.LittleEndian.PutUint64(h[8:], uint64(40+len(head)+len(data)))
		binary.LittleEndian.PutUint64(h[16:], uint64(40+len(head)))
		binary.LittleEndian.PutUint64(h[24:], n)
		binary.LittleEndian.PutUint64(h[32:], op)
		wmu.Lock()
		defer wmu.Unlock()
		_, err := c.Write(append(append(h, head...), data...))
		return err
	}
	status := func(n, code uint64) error { return reply(n, 1, binary.LittleEndian.AppendUint64(nil, code), nil) }
	local := func(name []byte) (string, bool) {
		s := strings.Trim(strings.TrimRight(string(name), "\x00"), "/")
		if get(p, func(p *Phone) bool { return p.NoData }) && strings.HasPrefix(s, "PhotoData") {
			return "", false
		}
		return filepath.Join(p.Root, filepath.FromSlash(s)), true
	}
	list := func(parts ...string) []byte {
		var b []byte
		for _, s := range parts {
			b = append(append(b, s...), 0)
		}
		return b
	}
	u64 := binary.LittleEndian.Uint64
	handle := func(n, op uint64, head []byte) error {
		now := atomic.AddInt64(&p.flight, 1)
		defer atomic.AddInt64(&p.flight, -1)
		p.Set(func(p *Phone) { p.MaxFlight = max(p.MaxFlight, now); p.Requests[op]++ })
		if d := get(p, func(p *Phone) time.Duration { return p.Latency }); d > 0 {
			time.Sleep(d)
		}
		switch op {
		case 3:
			dir, ok := local(head)
			if !ok {
				return status(n, 10)
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				return status(n, 8)
			}
			found := []string{".", ".."}
			for _, e := range entries {
				found = append(found, e.Name())
			}
			sort.Strings(found)
			return reply(n, 2, nil, list(found...))
		case 10:
			path, ok := local(head)
			if !ok {
				return status(n, 10)
			}
			st, err := os.Stat(path)
			if err != nil {
				return status(n, 8)
			}
			kind := "S_IFREG"
			if st.IsDir() {
				kind = "S_IFDIR"
			}
			birth := st.ModTime()
			p.Set(func(p *Phone) {
				if b, ok := p.Births["/"+strings.Trim(strings.TrimRight(string(head), "\x00"), "/")]; ok {
					birth = b
				}
			})
			return reply(n, 2, nil, list("st_size", strconv.FormatInt(st.Size(), 10), "st_blocks", strconv.FormatInt((st.Size()+511)/512, 10), "st_nlink", "1",
				"st_ifmt", kind, "st_mtime", strconv.FormatInt(st.ModTime().UnixNano(), 10), "st_birthtime", strconv.FormatInt(birth.UnixNano(), 10)))
		case 11:
			var total, free int64
			p.Set(func(p *Phone) { total, free = p.Total, p.Free })
			return reply(n, 2, nil, list("Model", "iPhone14,2", "FSTotalBytes", strconv.FormatInt(total, 10), "FSFreeBytes", strconv.FormatInt(free, 10), "FSBlockSize", "4096"))
		case 13:
			if len(head) > 9 && u64(head) == 2 && string(head[8:len(head)-1]) == "/com.apple.itunes.lock_sync" { // 동기화 자리
				return reply(n, 14, binary.LittleEndian.AppendUint64(nil, 1<<40), nil)
			}
			staging := len(head) > 9 && strings.HasPrefix(strings.TrimLeft(string(head[8:]), "/"), "PublicStaging/")
			if len(head) < 9 || u64(head) != 1 && !(u64(head) == 3 && staging) { // 사진이 있는 곳은 읽기로만 연다. 쓰는 것은 앱을 넣을 때뿐이다
				return status(n, 10)
			}
			path, ok := local(head[8:])
			if !ok {
				return status(n, 10)
			}
			f, err := os.Open(path)
			if u64(head) == 3 {
				f, err = os.Create(path)
			}
			if err != nil {
				return status(n, 8)
			}
			fmu.Lock()
			h := next
			next++
			files[h] = f
			p.Set(func(p *Phone) {
				if p.Corrupt != "" && strings.Contains(path, p.Corrupt) {
					flips[h], p.Corrupt = true, ""
				}
			})
			fmu.Unlock()
			return reply(n, 14, binary.LittleEndian.AppendUint64(nil, h), nil)
		case 9:
			dir, ok := local(head)
			if !ok || !strings.HasPrefix(strings.TrimLeft(string(head), "/"), "PublicStaging") || os.MkdirAll(dir, 0o755) != nil {
				return status(n, 10)
			}
			return status(n, 0)
		case 16:
			if len(head) < 8 {
				return status(n, 7)
			}
			fmu.Lock()
			f := files[u64(head)]
			fmu.Unlock()
			if f == nil {
				return status(n, 7)
			}
			if _, err := f.Write(head[8:]); err != nil {
				return status(n, 10)
			}
			return status(n, 0)
		case 0x1B:
			if len(head) < 16 || u64(head) != 1<<40 {
				return status(n, 7)
			}
			return status(n, 0)
		case 15, 0x27:
			if op == 0x27 && get(p, func(p *Phone) bool { return p.NoReadAt }) {
				return status(n, 15)
			}
			if len(head) < 16 || (op == 0x27 && len(head) < 24) {
				return status(n, 7)
			}
			fmu.Lock()
			f := files[u64(head)]
			flip := flips[u64(head)]
			delete(flips, u64(head))
			fmu.Unlock()
			if f == nil || u64(head[8:]) > 8<<20 {
				return status(n, 7)
			}
			buf := make([]byte, u64(head[8:]))
			var got int
			if op == 0x27 {
				got, _ = f.ReadAt(buf, int64(u64(head[16:])))
			} else {
				got, _ = io.ReadFull(f, buf)
			}
			if flip && got > 0 {
				buf[got/2] ^= 1
			}
			if r := get(p, func(p *Phone) int64 { return p.Rate }); r > 0 {
				time.Sleep(time.Duration(int64(got) * int64(time.Second) / r))
			}
			cut := false
			p.Set(func(p *Phone) {
				p.Sent += int64(got)
				if p.CutAfter > 0 && p.Sent >= p.CutAfter {
					p.CutAfter, cut = 0, true
				}
			})
			if cut {
				p.Unplug()
				return io.EOF
			}
			return reply(n, 2, nil, buf[:got])
		case 20:
			if len(head) >= 8 && u64(head) == 1<<40 {
				return status(n, 0)
			}
			fmu.Lock()
			f := files[u64(head)]
			delete(files, u64(head))
			fmu.Unlock()
			if f == nil {
				return status(n, 7)
			}
			f.Close()
			return status(n, 0)
		case 0x1D:
			if get(p, func(p *Phone) bool { return p.NoHash }) {
				return status(n, 15)
			}
			path, _ := local(head)
			f, err := os.Open(path)
			if err != nil {
				return status(n, 8)
			}
			defer f.Close()
			h := sha1.New()
			size, _ := io.Copy(h, f)
			if size == 0 {
				return status(n, 7)
			}
			return reply(n, 2, nil, h.Sum(nil))
		}
		return status(n, 6)
	}
	for {
		h := make([]byte, 40)
		if _, err := io.ReadFull(c, h); err != nil {
			return err
		}
		total, this, n, op := u64(h[8:]), u64(h[16:]), u64(h[24:]), u64(h[32:])
		if string(h[:8]) != "CFA6LPAA" || this < 40 || total < this {
			return errors.New("AFC 머리")
		}
		body := make([]byte, total-40)
		if _, err := io.ReadFull(c, body); err != nil {
			return err
		}
		if get(p, func(p *Phone) bool { return p.Shuffle }) && op != 15 && op != 20 {
			go func() {
				time.Sleep(time.Duration(mrand.Intn(4)) * time.Millisecond)
				if handle(n, op, body) != nil {
					c.Close()
				}
			}()
			continue
		}
		if err := handle(n, op, body); err != nil {
			return err
		}
	}
}
