package fakephone

import (
	"bufio"
	"crypto/sha1"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"howett.net/plist"
)

// 전체 백업의 아이폰 쪽. 진짜 아이폰이 PC 에 시키는 말과 순서를 흉내 낸다.

// BackupPlan 은 가짜 아이폰이 백업에서 할 일이다.
type BackupPlan struct {
	Files   int               // 담을 파일 수
	Changed int               // 앞선 백업 뒤에 바뀐 파일 수. 앞선 백업이 있으면 이것만 보낸다
	Ask     time.Duration     // 암호를 묻는 화면이 떠 있는 시간
	Refuse  int               // 0 이 아니면 이 오류로 그만둔다(암호를 넣지 않으면 208)
	CutAt   int               // 파일을 이만큼 보내고 끊는다(한 번)
	Escape  bool              // 백업 폴더 밖을 가리키는 못된 자리를 보낸다
	Now     map[int]int       // 파일마다 지금 몇 번째 내용인지
	Seen    []string          // PC 가 지나온 일
	Want    map[string]string // 끝난 뒤 있어야 할 파일(백업 폴더 안의 자리 → SHA-1)
}

var known = map[string]bool{"com.apple.afc": true, "com.apple.mobilebackup2": true, "com.apple.mobile.notification_proxy": true, "com.apple.mobile.installation_proxy": true, "com.apple.springboardservices": true, "com.apple.mobile.heartbeat": true}

func (p *Phone) serve(service string, c net.Conn) error {
	switch service {
	case "com.apple.mobilebackup2":
		return p.backup(c)
	case "com.apple.mobile.notification_proxy":
		return p.notices(c)
	case "com.apple.mobile.installation_proxy":
		return p.installed(c)
	case "com.apple.springboardservices":
		return p.icons(c)
	case "com.apple.mobile.heartbeat":
		return p.heart(c)
	}
	return p.afc(c)
}

// Air 는 케이블 없이 Wi-Fi 로 부를 수 있는 관리 창구를 열고 그 자리를 돌려준다.
func (p *Phone) Air() (port int, err error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				if get(p, func(p *Phone) bool { return p.Wireless }) {
					_ = p.lockdown(c, true)
				}
			}()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func (p *Phone) open(service string) (port int, err error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	go func() {
		defer l.Close()
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		t := tls.Server(c, p.tls)
		if t.Handshake() == nil {
			_ = p.serve(service, t)
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, nil
}

type talk struct {
	c  net.Conn
	r  *bufio.Reader
	mu sync.Mutex
}

func newTalk(c net.Conn) *talk { return &talk{c: c, r: bufio.NewReader(c)} }

func (t *talk) say(v any) error {
	b, err := plist.Marshal(v, plist.BinaryFormat)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	_, err = t.c.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...))
	return err
}

func (t *talk) block() ([]byte, error) {
	var n [4]byte
	if _, err := io.ReadFull(t.r, n[:]); err != nil {
		return nil, err
	}
	b := make([]byte, binary.BigEndian.Uint32(n[:]))
	_, err := io.ReadFull(t.r, b)
	return b, err
}

func (t *talk) hear(v any) error {
	b, err := t.block()
	if err != nil {
		return err
	}
	_, err = plist.Unmarshal(b, v)
	return err
}

func (p *Phone) heart(c net.Conn) error {
	t := newTalk(c)
	for {
		if err := t.say(map[string]any{"Command": "Marco", "Interval": 10}); err != nil {
			return err
		}
		var m struct{ Command string }
		if err := t.hear(&m); err != nil || m.Command != "Polo" {
			return errors.Join(err, errors.New("심장 소리가 없음"))
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func (p *Phone) notices(c net.Conn) error {
	t := newTalk(c)
	p.Set(func(p *Phone) {
		if p.heard == nil {
			p.heard = map[net.Conn]map[string]bool{}
		}
		p.heard[c] = map[string]bool{}
	})
	defer p.Set(func(p *Phone) { delete(p.heard, c) })
	for {
		var m struct{ Command, Name string }
		if err := t.hear(&m); err != nil {
			return err
		}
		p.Set(func(p *Phone) {
			if m.Command == "ObserveNotification" {
				p.heard[c][m.Name] = true
			} else {
				p.Backup.Seen = append(p.Backup.Seen, m.Name[strings.LastIndex(m.Name, ".")+1:])
			}
		})
	}
}

func (p *Phone) shout(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for c, names := range p.heard {
		if names[name] {
			b, _ := plist.Marshal(map[string]any{"Command": "RelayNotification", "Name": name}, plist.XMLFormat)
			_, _ = c.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...))
		}
	}
}

func (p *Phone) installed(c net.Conn) error {
	t := newTalk(c)
	var m map[string]any
	if err := t.hear(&m); err != nil {
		return err
	}
	for _, id := range []string{"com.kakao.talk", "app.movebox.phone"} {
		one := map[string]any{"CFBundleIdentifier": id}
		if id == "com.kakao.talk" {
			one["ApplicationSINF"], one["iTunesMetadata"] = []byte("sinf"), []byte("meta")
		}
		if err := t.say(map[string]any{"Status": "BrowsingApplications", "CurrentList": []any{one}}); err != nil {
			return err
		}
	}
	return t.say(map[string]any{"Status": "Complete"})
}

func (p *Phone) icons(c net.Conn) error {
	t := newTalk(c)
	for {
		var m map[string]any
		if err := t.hear(&m); err != nil {
			return err
		}
		if err := t.say(map[string]any{"pngData": []byte("PNG")}); err != nil {
			return err
		}
	}
}

func content(i, round int) []byte {
	r := rand.New(rand.NewSource(int64(i)*1000 + int64(round)))
	b := make([]byte, 1+r.Intn(180_000))
	r.Read(b)
	return b
}

func digest(b []byte) string { s := sha1.Sum(b); return hex.EncodeToString(s[:]) }

func (p *Phone) backup(c net.Conn) error {
	t := newTalk(c)
	seen := func(s string) { p.Set(func(p *Phone) { p.Backup.Seen = append(p.Backup.Seen, s) }) }
	if err := t.say([]any{"DLMessageVersionExchange", uint64(300), uint64(0)}); err != nil {
		return err
	}
	var m []any
	if err := t.hear(&m); err != nil || len(m) < 3 || m[1] != "DLVersionsOk" || m[2] != uint64(300) {
		return fmt.Errorf("인사 %v %v", m, err)
	}
	if err := t.say([]any{"DLMessageDeviceReady"}); err != nil {
		return err
	}
	ask := func() (map[string]any, error) {
		m = nil
		if err := t.hear(&m); err != nil {
			return nil, err
		}
		if len(m) < 2 || m[0] != "DLMessageProcessMessage" {
			return nil, fmt.Errorf("말 %v", m)
		}
		return m[1].(map[string]any), nil
	}
	hello, err := ask()
	if err != nil || hello["MessageName"] != "Hello" {
		return fmt.Errorf("규격 %v %v", hello, err)
	}
	if err = t.say([]any{"DLMessageProcessMessage", map[string]any{"MessageName": "Response", "ErrorCode": uint64(0), "ProtocolVersion": 2.1}}); err != nil {
		return err
	}
	want, err := ask()
	if err != nil || want["MessageName"] != "Backup" || want["TargetIdentifier"] != UDID {
		return fmt.Errorf("백업 청함 %v %v", want, err)
	}
	// 시키고 답을 듣는다
	order := func(v ...any) (int64, any, error) {
		if err := t.say(v); err != nil {
			return 0, nil, err
		}
		return p.answer(t)
	}
	plan := get(p, func(p *Phone) BackupPlan { return p.Backup })
	if code, free, err := order("DLMessageGetFreeDiskSpace", nothing(), uint64(0)); err != nil || code != 0 || free == uint64(0) {
		return fmt.Errorf("남은 자리 %v %v %v", code, free, err)
	}
	old := map[string][]byte{}
	if err = p.fetch(t, old, UDID+"/Status.plist", UDID+"/Info.plist", UDID+"/Manifest.db", UDID+"/없는 파일"); err != nil {
		return err
	}
	if old[UDID+"/Info.plist"] == nil || old[UDID+"/Status.plist"] == nil {
		return errors.New("겉표지를 받지 못함")
	}
	if plan.Ask > 0 {
		p.shout("com.apple.LocalAuthentication.ui.presented")
		time.Sleep(plan.Ask)
		p.shout("com.apple.LocalAuthentication.ui.dismissed")
	}
	if plan.Refuse != 0 {
		return t.say([]any{"DLMessageProcessMessage", map[string]any{"MessageName": "Response", "ErrorCode": uint64(plan.Refuse), "ErrorDescription": "MBErrorDomain"}})
	}
	again := len(old[UDID+"/Manifest.db"]) > 0
	now := map[int]int{}
	for i, v := range plan.Now {
		now[i] = v
	}
	if again {
		for i := range plan.Changed {
			now[i]++
		}
	}
	if plan.Escape {
		return p.push(t, 1, map[string][]byte{"../../밖.txt": []byte("x")}, nil)
	}
	if code, _, err := order("DLMessageCreateDirectory", UDID+"/Snapshot", map[string]any{}); err != nil || code != 0 {
		return fmt.Errorf("폴더 %d %v", code, err)
	}
	send, wanted := map[string][]byte{}, map[string]string{}
	for i := range plan.Files {
		b := content(i, now[i])
		n := digest([]byte(fmt.Sprint("파일", i)))
		wanted[UDID+"/"+n[:2]+"/"+n] = digest(b)
		if !again || i < plan.Changed {
			send[UDID+"/Snapshot/"+n[:2]+"/"+n] = b
		}
	}
	made := map[string]bool{} // 진짜 아이폰은 폴더를 먼저 만들게 한다
	for k := range send {
		d := k[:strings.LastIndexByte(k, '/')]
		for _, d := range []string{d, strings.Replace(d, "/Snapshot", "", 1)} {
			if !made[d] {
				made[d] = true
				if code, _, err := order("DLMessageCreateDirectory", d, map[string]any{}); err != nil || code != 0 {
					return fmt.Errorf("폴더 %d %v", code, err)
				}
			}
		}
	}
	if err = p.push(t, 40, send, &plan); err != nil {
		return err
	}
	moves := map[string]any{}
	for k := range send {
		moves[k] = strings.Replace(k, "/Snapshot", "", 1)
	}
	if code, _, err := order("DLMessageMoveItems", moves, uint64(len(moves)), 80.0); err != nil || code != 0 {
		return fmt.Errorf("옮기기 %d %v", code, err)
	}
	end := map[string][]byte{UDID + "/Manifest.db": []byte(fmt.Sprint("목록", now)), UDID + "/Manifest.plist": []byte("manifest")}
	end[UDID+"/Status.plist"], _ = plist.Marshal(map[string]any{"SnapshotState": "finished", "IsFullBackup": !again}, plist.BinaryFormat)
	if err = p.push(t, 95, end, nil); err != nil {
		return err
	}
	for k, b := range end {
		wanted[k] = digest(b)
	}
	if code, _, err := order("DLMessageRemoveItems", []any{UDID + "/Snapshot"}, uint64(1), 99.0); err != nil || code != 0 {
		return fmt.Errorf("치우기 %d %v", code, err)
	}
	if code, list, err := order("DLContentsOfDirectory", UDID, nothing()); err != nil || code != 0 || list.(map[string]any)["Snapshot"] != nil || list.(map[string]any)["Manifest.db"] == nil {
		return fmt.Errorf("목록 %d %v", code, err)
	}
	if code, _, err := order("DLMessagePurgeDiskSpace", uint64(1), nothing()); err != nil || code == 0 {
		return fmt.Errorf("비우기 %d %v", code, err)
	}
	p.Set(func(p *Phone) { p.Backup.Want, p.Backup.Now = wanted, now })
	seen("끝")
	return t.say([]any{"DLMessageProcessMessage", map[string]any{"MessageName": "Response", "ErrorCode": uint64(0)}})
}

func nothing() string { return "___EmptyParameterString___" }

func (p *Phone) answer(t *talk) (int64, any, error) {
	var m []any
	if err := t.hear(&m); err != nil {
		return 0, nil, err
	}
	if len(m) < 4 || m[0] != "DLMessageStatusResponse" {
		return 0, nil, fmt.Errorf("답 %v", m)
	}
	switch n := m[1].(type) {
	case uint64:
		return int64(n), m[3], nil
	case int64:
		return n, m[3], nil
	}
	return 0, nil, fmt.Errorf("답의 번호 %v", m[1])
}

// fetch 는 PC 에 있는 파일을 받아 온다.
func (p *Phone) fetch(t *talk, into map[string][]byte, names ...string) error {
	list := []any{}
	for _, n := range names {
		list = append(list, n)
	}
	if err := t.say([]any{"DLMessageDownloadFiles", list, map[string]any{}, 1.0}); err != nil {
		return err
	}
	missing := 0
	for {
		name, err := t.block()
		if err != nil {
			return err
		}
		if len(name) == 0 {
			break
		}
		if !slices.Contains(names, string(name)) {
			return fmt.Errorf("청하지 않은 파일 %s", name)
		}
		var data []byte
		for {
			b, err := t.block()
			if err != nil || len(b) == 0 {
				return fmt.Errorf("조각 %v", err)
			}
			if b[0] == 0x0C {
				data = append(data, b[1:]...)
				continue
			}
			if b[0] == 0 {
				into[string(name)] = append([]byte{}, data...)
			} else if b[0] == 6 {
				missing++
			}
			break
		}
	}
	code, _, err := p.answer(t)
	if err != nil || missing > 0 && code != -13 || missing == 0 && code != 0 {
		return fmt.Errorf("받기의 답 %d(%d개 없음) %v", code, missing, err)
	}
	return nil
}

// push 는 파일들을 PC 에 보낸다.
func (p *Phone) push(t *talk, progress float64, files map[string][]byte, plan *BackupPlan) error {
	if err := t.say([]any{"DLMessageUploadFiles", map[string]any{}, progress, uint64(0)}); err != nil {
		return err
	}
	w := bufio.NewWriterSize(t.c, 128<<10)
	word := func(b []byte) { _, _ = w.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...)) }
	sent := 0
	names := []string{}
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		if plan != nil && plan.CutAt > 0 && sent == plan.CutAt {
			w.Flush()
			p.Set(func(p *Phone) { p.Backup.CutAt = 0 })
			return errors.New("끊음")
		}
		word([]byte("/var/mobile/" + n))
		word([]byte(n))
		for b := files[n]; len(b) > 0; {
			k := min(len(b), 70_000)
			word(append([]byte{0x0C}, b[:k]...))
			b = b[k:]
		}
		if sent%7 == 3 { // 진짜 아이폰은 성공해도 이 표시로 끝내기도 한다
			word(append([]byte{0x0B}, "ok"...))
		} else {
			word([]byte{0})
		}
		sent++
	}
	word(nil)
	if err := w.Flush(); err != nil {
		return err
	}
	code, _, err := p.answer(t)
	if err != nil || code != 0 {
		return fmt.Errorf("보내기의 답 %d %v", code, err)
	}
	return nil
}
