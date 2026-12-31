package fakephone

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"howett.net/plist"
)

// 도우미(signer 폴더의 Rust 프로그램)의 시험용 대역. 같은 말을 쓰지만 Apple 에 묻지 않고 허가를 스스로 만든다.
//
// dir 폴더의 파일로 부린다:
//
//	account  로그인해 둔 계정. 로그인하면 생긴다
//	fail     한 줄에 '일 갈래'(renew net). 그 일을 이 갈래로 실패한다
//	cert     새 허가에 넣을 인증서의 이름들. 없으면 cert-1
//	days     새 허가의 날수. 없으면 7
//	calls    지금까지 시킨 일들
//
// 계정은 me@movebox.invalid, 암호는 right, 확인 번호는 123456 이다.
const (
	SignerTeam  = "ABCDE12345"
	SignerEmail = "me@movebox.invalid"
)

type signerFail struct {
	Kind string `json:"kind"`
	Code int64  `json:"code"`
	Text string `json:"text"`
}

func (f *signerFail) Error() string { return f.Kind + " " + f.Text }

// Signer 는 도우미처럼 일 하나를 한다. 돌려주는 것은 프로그램의 끝맺음 값이다.
func Signer(dir string, in io.Reader, out io.Writer) int {
	lines := bufio.NewScanner(in)
	lines.Buffer(nil, 1<<20)
	say := func(v any) { b, _ := json.Marshal(v); fmt.Fprintf(out, "%s\n", b) }
	hear := func(v any) bool { return lines.Scan() && json.Unmarshal(lines.Bytes(), v) == nil }
	read := func(name, or string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if s := strings.TrimSpace(string(b)); err == nil && s != "" {
			return s
		}
		return or
	}
	var ask struct {
		Do, Email, Password, Team, App, UDID, IPA string
		Replace                                   bool
	}
	if !hear(&ask) {
		return 2
	}
	if f, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, ask.Do)
		f.Close()
	}
	done, err := func() (any, error) {
		for _, l := range strings.Split(read("fail", ""), "\n") {
			if do, kind, ok := strings.Cut(strings.TrimSpace(l), " "); ok && do == ask.Do && !(kind == "certs" && ask.Replace) {
				return nil, &signerFail{Kind: kind, Code: -22421, Text: "시키는 대로 실패함"}
			}
		}
		account := read("account", "")
		if account == "" && (ask.Do == "renew" || ask.Do == "install") {
			return nil, &signerFail{Kind: "login", Text: "로그인한 적이 없음"}
		}
		days, _ := strconv.Atoi(read("days", "7"))
		permit := func(app string) []byte {
			return MakePermit(app, SignerTeam, ask.UDID, time.Now().AddDate(0, 0, days), strings.Fields(read("cert", "cert-1"))...)
		}
		me := map[string]any{"email": "m***e@movebox.invalid", "team": SignerTeam, "until": time.Now().AddDate(1, 0, 0).UnixMilli()}
		switch ask.Do {
		case "status":
			if account == "" {
				return map[string]any{}, nil
			}
			return me, nil
		case "login":
			switch {
			case ask.Email != SignerEmail || ask.Password != "right":
				return nil, &signerFail{Kind: "password", Code: -20101, Text: "Your Apple ID or password is incorrect."}
			case ask.Team != "" && ask.Team != SignerTeam:
				return nil, &signerFail{Kind: "team", Text: "앱을 넣은 계정이 아님"}
			}
			q := map[string]any{"ask": "code", "sms": false, "choose": false, "numbers": []any{map[string]any{"id": 1, "text": "•••-••••-••12"}}, "wrong": nil}
			for {
				say(q)
				var a struct {
					Code           string
					SMS            int
					Devices, Again bool
				}
				if !hear(&a) {
					return nil, &signerFail{Kind: "stop", Text: "그만둠"}
				}
				q["wrong"] = nil
				switch {
				case a.SMS != 0:
					q["sms"] = true
				case a.Devices:
					q["sms"] = false
				case a.Again:
				case a.Code == "123456":
					return me, os.WriteFile(filepath.Join(dir, "account"), []byte(ask.Email), 0o600)
				case a.Code == "":
					return nil, &signerFail{Kind: "stop", Text: "그만둠"}
				default:
					q["wrong"] = "Incorrect verification code."
				}
			}
		case "renew":
			time.Sleep(300 * time.Millisecond)
			return map[string]any{"permit": permit(ask.App)}, nil
		case "install":
			app, err := unpack(ask.IPA, AppID, permit(AppID))
			if err != nil {
				return nil, err
			}
			defer os.RemoveAll(filepath.Dir(app))
			say(map[string]any{"progress": 0.4})
			return map[string]any{}, putApp(app, ask.UDID, say)
		case "logout":
			_ = os.Remove(filepath.Join(dir, "account"))
			return map[string]any{}, nil
		}
		return nil, &signerFail{Kind: "ask", Text: "모르는 일 " + ask.Do}
	}()
	if err == nil {
		say(map[string]any{"done": done})
		return 0
	}
	var f *signerFail
	if !errors.As(err, &f) {
		f = &signerFail{Kind: "other", Text: err.Error()}
	}
	say(map[string]any{"error": f})
	return 1
}

// MakeIPA 는 시험용 앱 파일을 만든다. version 은 2026.12.31.28 처럼 적는다.
func MakeIPA(name, version string) error {
	i := strings.LastIndex(version, ".")
	if i < 0 {
		return errors.New("판이 이상함 " + version)
	}
	info, err := plist.Marshal(map[string]any{"CFBundleIdentifier": "app.movebox.personal", "CFBundleShortVersionString": version[:i], "CFBundleVersion": version[i+1:], "CFBundleName": "MoveBox", "CFBundleExecutable": "MoveBox"}, plist.BinaryFormat)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, f := range []struct {
		name string
		body []byte
	}{{"Payload/MoveBox.app/Info.plist", info}, {"Payload/MoveBox.app/MoveBox", bytes.Repeat([]byte("MoveBox "), 400_000)}, {"Payload/MoveBox.app/ko.lproj/InfoPlist.strings", []byte("CFBundleDisplayName = \"무브박스\";")}} {
		w, err := z.Create(f.name)
		if err != nil {
			return err
		}
		if _, err = w.Write(f.body); err != nil {
			return err
		}
	}
	if err = z.Close(); err != nil {
		return err
	}
	return os.WriteFile(name, b.Bytes(), 0o644)
}

// unpack 은 앱 파일을 풀어 번호를 바꾸고 허가를 넣는다.
func unpack(ipa, id string, permit []byte) (string, error) {
	z, err := zip.OpenReader(ipa)
	if err != nil {
		return "", err
	}
	defer z.Close()
	dir, err := os.MkdirTemp("", "movebox-signer")
	if err != nil {
		return "", err
	}
	app := ""
	for _, f := range z.File {
		name, ok := strings.CutPrefix(f.Name, "Payload/")
		if !ok || name == "" || strings.HasSuffix(name, "/") || !filepath.IsLocal(name) {
			continue
		}
		if app == "" {
			top, _, _ := strings.Cut(name, "/")
			app = filepath.Join(dir, top)
		}
		r, err := f.Open()
		if err != nil {
			return "", err
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			return "", err
		}
		to := filepath.Join(dir, filepath.FromSlash(name))
		if to == filepath.Join(app, "Info.plist") {
			var info map[string]any
			if _, err = plist.Unmarshal(b, &info); err != nil {
				return "", err
			}
			info["CFBundleIdentifier"] = id
			if b, err = plist.Marshal(info, plist.BinaryFormat); err != nil {
				return "", err
			}
		}
		_ = os.MkdirAll(filepath.Dir(to), 0o755)
		if err = os.WriteFile(to, b, 0o644); err != nil {
			return "", err
		}
	}
	return app, os.WriteFile(filepath.Join(app, "embedded.mobileprovision"), permit, 0o644)
}

// putApp 은 앱을 가짜 아이폰에 넣는다. MOVEBOX_REAL_SIGNER 가 있으면 진짜 도우미가 진짜 방법(파일 창구로 올리고 설치 창구에 시킨다)으로 넣는다.
func putApp(app, udid string, say func(any)) error {
	if real := os.Getenv("MOVEBOX_REAL_SIGNER"); real != "" {
		c := exec.Command(real)
		ask, _ := json.Marshal(map[string]any{"do": "put", "app": app, "udid": udid})
		c.Stdin = strings.NewReader(string(ask) + "\n")
		said, err := c.CombinedOutput()
		if fmt.Fprintf(os.Stderr, "진짜 도우미: %s\n", said); err != nil {
			return &signerFail{Kind: "phone", Text: err.Error() + " " + string(said)}
		}
		return nil
	}
	c, err := net.Dial("tcp", os.Getenv("USBMUXD_SOCKET_ADDRESS"))
	if err != nil {
		return err
	}
	defer c.Close()
	body, _ := plist.Marshal(map[string]any{"MessageType": "Take", "PairRecordID": app}, plist.XMLFormat)
	head := make([]byte, 16)
	for i, v := range []uint32{uint32(16 + len(body)), 1, 8, 1} {
		binary.LittleEndian.PutUint32(head[i*4:], v)
	}
	if _, err = c.Write(append(head, body...)); err != nil {
		return err
	}
	if _, err = io.ReadFull(c, head); err != nil {
		return err
	}
	back := make([]byte, binary.LittleEndian.Uint32(head)-16)
	if _, err = io.ReadFull(c, back); err != nil {
		return err
	}
	var r struct {
		Number int
		Why    string
	}
	if _, err = plist.Unmarshal(back, &r); err != nil || r.Number != 0 {
		return &signerFail{Kind: map[bool]string{true: "cable", false: "phone"}[r.Number == 2], Text: r.Why}
	}
	say(map[string]any{"progress": 0.9})
	return nil
}
