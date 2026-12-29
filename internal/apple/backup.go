package apple

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"howett.net/plist"

	"movebox/internal/drive"
)

// 아이폰 전체 백업. Apple 의 프로그램이 하는 것과 같은 창구(mobilebackup2)를 쓰고, 같은 모양으로 저장한다.
// 그래서 'Apple 기기' 앱이나 iTunes 로 그대로 복원할 수 있다. 무엇을 담을지는 아이폰이 정하고, PC 는 아이폰이 시키는 대로 파일을 적고 지운다.

// BackupNews 는 백업하는 동안 알려 줄 것들이다.
type BackupNews struct {
	Progress func(done float64, files int, bytes int64)
	Passcode func(waiting bool) // 아이폰이 암호를 묻는 화면을 띄우거나 닫음
}

// BackupError 는 아이폰이 백업을 그만둔 까닭이다.
type BackupError struct {
	Code int
	Text string
}

func (e *BackupError) Error() string { return fmt.Sprintf("백업 오류 %d %s", e.Code, e.Text) }

const nothing = "___EmptyParameterString___"

const ( // 파일을 주고받을 때 조각 앞에 붙는 표시
	markDone  = 0x00
	markLocal = 0x06
	markFar   = 0x0B
	markData  = 0x0C
)

type backup struct {
	l     *link
	root  string // 백업 폴더. 그 안에 아이폰 번호로 된 폴더가 생긴다
	news  BackupNews
	log   func(string, ...any)
	done  float64
	files int
	bytes int64
	told  time.Time
}

// Encrypts 는 이 아이폰의 백업이 암호화되는지 본다. 암호화할 때만 암호와 건강 자료가 함께 담긴다.
func (p *Phone) Encrypts() bool {
	l, err := p.session()
	if err != nil {
		return false
	}
	defer l.c.Close()
	var v struct{ Value bool }
	_ = l.ask("GetValue", map[string]any{"Domain": "com.apple.mobile.backup", "Key": "WillEncrypt"}, &v)
	return v.Value
}

// Backup 은 아이폰 전체를 root 폴더에 백업한다. 앞서 한 백업이 있으면 바뀐 것만 받는다.
func (p *Phone) Backup(ctx context.Context, root string, news BackupNews, log func(string, ...any)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p.beat(ctx)
	folder := filepath.Join(root, p.Device.UDID)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	c, err := p.service("com.apple.mobilebackup2")
	if err != nil {
		return err
	}
	defer c.Close()
	go func() { <-ctx.Done(); c.Close() }() // 멈추면 바로 끊는다. 다음에 이어서 한다
	b := &backup{l: newLink(c), root: root, news: news, log: log}
	if err = b.greet(); err != nil {
		return err
	}
	release := p.hold(ctx, news, log)
	defer release()
	info, err := p.describe(log)
	if err != nil {
		return err
	}
	data, err := plist.MarshalIndent(info, plist.XMLFormat, "\t")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(folder, "Info.plist"), data, 0o644); err != nil {
		return err
	}
	status := filepath.Join(folder, "Status.plist")
	if _, err = os.Stat(status); err != nil {
		data, _ = plist.Marshal(map[string]any{"BackupState": "new", "Date": time.Now().UTC().Truncate(time.Second), "IsFullBackup": true, "Version": "3.3", "SnapshotState": "finished", "UUID": guid()}, plist.BinaryFormat)
		if err = os.WriteFile(status, data, 0o644); err != nil {
			return err
		}
	}
	if f, err := os.OpenFile(filepath.Join(folder, "Manifest.plist"), os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		f.Close()
	}
	if err = b.say(map[string]any{"MessageName": "Backup", "TargetIdentifier": p.Device.UDID, "SourceIdentifier": p.Device.UDID, "Options": map[string]any{}}); err != nil {
		return err
	}
	if err = b.obey(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	var end struct{ SnapshotState string }
	if data, err = os.ReadFile(status); err != nil {
		return err
	}
	if _, err = plist.Unmarshal(data, &end); err != nil || end.SnapshotState != "finished" {
		return fail(Broken, err, "백업이 끝까지 되지 않음(%s)", end.SnapshotState)
	}
	return nil
}

func guid() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0F|0x40, b[8]&0x3F|0x80
	return strings.ToUpper(fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]))
}

// greet 은 서로 아는 규격을 맞춘다.
func (b *backup) greet() error {
	hello, err := b.hear()
	if err != nil {
		return err
	}
	if name(hello) != "DLMessageVersionExchange" || len(hello) < 2 {
		return fail(Broken, nil, "백업 인사 %v", name(hello))
	}
	if err = b.l.write([]any{"DLMessageVersionExchange", "DLVersionsOk", hello[1]}, true); err != nil {
		return err
	}
	if hello, err = b.hear(); err != nil {
		return err
	}
	if name(hello) != "DLMessageDeviceReady" {
		return fail(Broken, nil, "백업 인사 %v", name(hello))
	}
	if err = b.say(map[string]any{"MessageName": "Hello", "SupportedProtocolVersions": []float64{2.0, 2.1}}); err != nil {
		return err
	}
	if hello, err = b.hear(); err != nil {
		return err
	}
	if m, _ := at(hello, 1).(map[string]any); name(hello) != "DLMessageProcessMessage" || number(m["ErrorCode"]) != 0 {
		return fail(Broken, nil, "백업 규격이 맞지 않음 %v", m["ErrorCode"])
	}
	return nil
}

func (b *backup) hear() (m []any, err error) { err = b.l.read(&m); return }
func (b *backup) say(m map[string]any) error {
	return b.l.write([]any{"DLMessageProcessMessage", m}, true)
}

func at(m []any, i int) any {
	if i < len(m) {
		return m[i]
	}
	return nil
}

func name(m []any) string { s, _ := at(m, 0).(string); return s }

func number(v any) float64 {
	switch n := v.(type) {
	case uint64:
		return float64(n)
	case int64:
		return float64(n)
	case float64:
		return n
	}
	return 0
}

func (b *backup) answer(code int, text string, more any) error {
	if text == "" {
		text = nothing
	}
	if more == nil {
		more = map[string]any{}
	}
	return b.l.write([]any{"DLMessageStatusResponse", code, text, more}, true)
}

// result 는 파일 일의 결과를 아이폰이 아는 번호로 알린다.
func (b *backup) result(err error) error {
	if err == nil {
		return b.answer(0, "", nil)
	}
	b.log("백업: %v", err)
	code := -1
	switch {
	case errors.Is(err, fs.ErrNotExist):
		code = -6
	case errors.Is(err, fs.ErrExist):
		code = -7
	case drive.Kind(err) == "full":
		code = -15
	case drive.Kind(err) != "":
		code = -11
	}
	return b.answer(code, err.Error(), nil)
}

// local 은 아이폰이 말한 자리를 백업 폴더 안의 자리로 바꾼다. 폴더 밖은 가리킬 수 없다.
func (b *backup) local(p string) (string, error) {
	p = strings.TrimPrefix(p, "/")
	if p != "" && !filepath.IsLocal(filepath.FromSlash(p)) {
		return "", fail(Broken, nil, "백업 폴더 밖의 자리 %q", p)
	}
	return filepath.Join(b.root, filepath.FromSlash(p)), nil
}

func (b *backup) tell(done float64) {
	if done > 0 {
		b.done = max(b.done, min(done/100, 1))
	}
	if time.Since(b.told) > 200*time.Millisecond && b.news.Progress != nil {
		b.told = time.Now()
		b.news.Progress(b.done, b.files, b.bytes)
	}
}

// obey 는 아이폰이 시키는 일을 끝날 때까지 한다.
func (b *backup) obey() error {
	for {
		m, err := b.hear()
		if err != nil {
			return err
		}
		switch what := name(m); what {
		case "DLMessageDownloadFiles":
			b.tell(number(at(m, 3)))
			err = b.give(m)
		case "DLMessageUploadFiles":
			b.tell(number(at(m, 2)))
			err = b.take()
		case "DLMessageGetFreeDiskSpace":
			_, free := drive.Space(b.root)
			err = b.answer(0, "", uint64(max(free, 0)))
		case "DLMessagePurgeDiskSpace":
			err = b.answer(-1, "Operation not supported", nil)
		case "DLContentsOfDirectory":
			err = b.contents(m)
		case "DLMessageCreateDirectory":
			p, e := b.local(text(at(m, 1)))
			if e == nil {
				e = os.MkdirAll(p, 0o755)
			}
			err = b.result(e)
		case "DLMessageMoveFiles", "DLMessageMoveItems":
			b.tell(number(at(m, 3)))
			err = b.result(b.move(m))
		case "DLMessageRemoveFiles", "DLMessageRemoveItems":
			b.tell(number(at(m, 3)))
			err = b.result(b.remove(m))
		case "DLMessageCopyItem":
			err = b.result(b.copyItem(text(at(m, 1)), text(at(m, 2))))
		case "DLMessageDisconnect":
			return fail(Unplugged, nil, "아이폰이 백업을 끊음")
		case "DLMessageProcessMessage":
			end, _ := at(m, 1).(map[string]any)
			if code := int(number(end["ErrorCode"])); code != 0 {
				return &BackupError{code, text(end["ErrorDescription"])}
			}
			b.told = time.Time{}
			b.tell(100)
			_ = b.l.write([]any{"DLMessageDisconnect", nothing}, true)
			return nil
		default:
			b.log("백업: 모르는 말 %s", what)
			err = b.answer(-1, "Operation not supported", nil)
		}
		if err != nil {
			return err
		}
	}
}

func text(v any) string { s, _ := v.(string); return s }

// take 는 아이폰이 보내는 파일들을 받아 적는다.
func (b *backup) take() error {
	var trouble error
	for {
		n, err := b.l.length()
		if err != nil {
			return err
		}
		if n == 0 {
			return b.result(trouble)
		}
		if _, err = b.l.take(n); err != nil { // 아이폰 안에서의 이름. 쓰지 않는다
			return err
		}
		if n, err = b.l.length(); err != nil {
			return err
		}
		raw, err := b.l.take(n)
		if err != nil {
			return err
		}
		to, err := b.local(string(raw))
		if err != nil {
			return err
		}
		if trouble == nil {
			if trouble, err = b.takeOne(to); err != nil {
				return err
			}
		} else if _, err = b.takeOne(""); err != nil { // 디스크에 문제가 생겼어도 보내던 것은 끝까지 흘려보내야 말이 이어진다
			return err
		}
	}
}

// takeOne 은 파일 하나를 받는다. 디스크의 문제(trouble)와 연결의 문제(err)를 나누어 돌려준다.
func (b *backup) takeOne(to string) (trouble, err error) {
	var f *os.File
	var w io.Writer = io.Discard
	if to != "" {
		if f, trouble = os.Create(to); trouble != nil && errors.Is(trouble, fs.ErrNotExist) {
			if trouble = os.MkdirAll(filepath.Dir(to), 0o755); trouble == nil {
				f, trouble = os.Create(to)
			}
		}
		if trouble == nil {
			w = f
		}
	}
	for some := false; ; some = true {
		n, err := b.l.length()
		if err != nil || n == 0 {
			if f != nil {
				f.Close()
			}
			return trouble, err
		}
		kind, err := b.l.r.ReadByte()
		if err != nil {
			if f != nil {
				f.Close()
			}
			return trouble, fail(Unplugged, err, "받기")
		}
		if kind != markData {
			if f != nil {
				if e := f.Close(); trouble == nil {
					trouble = e
				}
				b.files++
			}
			if n > 1 {
				why, err := b.l.take(n - 1)
				if err != nil {
					return trouble, err
				}
				if kind == markFar && !some { // 백업하는 사이에 바뀌거나 사라진 파일이다. 아이폰이 알아서 처리한다. 내용 뒤에 오는 이 표시는 그저 끝이라는 뜻이다
					b.log("백업: 아이폰이 보내지 못한 파일 %s: %s", filepath.Base(to), strings.TrimSpace(string(why)))
				}
			}
			b.tell(0)
			return trouble, nil
		}
		for left := int64(n - 1); left > 0; {
			got, err := io.CopyN(w, b.l.r, left)
			left -= got
			b.bytes += got
			if err == nil {
				continue
			}
			if drive.Kind(err) == "" && w != io.Discard { // 디스크의 오류인지 연결의 오류인지 가린다
				var pe *fs.PathError
				if !errors.As(err, &pe) {
					f.Close()
					return trouble, fail(Unplugged, err, "받기")
				}
			} else if w == io.Discard {
				return trouble, fail(Unplugged, err, "받기")
			}
			trouble, w = err, io.Discard
			if _, err = io.CopyN(io.Discard, b.l.r, left); err != nil {
				f.Close()
				return trouble, fail(Unplugged, err, "받기")
			}
			left = 0
		}
		b.tell(0)
	}
}

// give 는 앞선 백업의 기록 같은, 아이폰이 청하는 파일들을 보낸다.
func (b *backup) give(m []any) error {
	list, _ := at(m, 1).([]any)
	bad := map[string]any{}
	for _, x := range list {
		p := text(x)
		if err := b.raw(append(binary.BigEndian.AppendUint32(nil, uint32(len(p))), p...)); err != nil {
			return err
		}
		local, err := b.local(p)
		if err == nil {
			err = b.giveOne(local)
		}
		var lost *Error
		if errors.As(err, &lost) && lost.Code == Unplugged {
			return err
		}
		if err != nil {
			code, word := -1, "Unknown error"
			if errors.Is(err, fs.ErrNotExist) {
				code, word = -6, "No such file or directory"
			}
			bad[p] = map[string]any{"DLFileErrorString": word, "DLFileErrorCode": code}
			if err = b.raw(append(append(binary.BigEndian.AppendUint32(nil, uint32(len(word)+1)), markLocal), word...)); err != nil {
				return err
			}
		}
	}
	if err := b.raw([]byte{0, 0, 0, 0}); err != nil {
		return err
	}
	if len(bad) > 0 {
		return b.answer(-13, "Multi status", bad)
	}
	return b.answer(0, "", nil)
}

func (b *backup) raw(p []byte) error {
	if _, err := b.l.c.Write(p); err != nil {
		return fail(Unplugged, err, "보내기")
	}
	return nil
}

func (b *backup) giveOne(p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, 5+(1<<20))
	for {
		n, err := io.ReadFull(f, buf[5:])
		if n > 0 {
			binary.BigEndian.PutUint32(buf, uint32(n+1))
			buf[4] = markData
			if e := b.raw(buf[:5+n]); e != nil {
				return e
			}
		}
		if err != nil {
			break
		}
	}
	return b.raw([]byte{0, 0, 0, 1, markDone})
}

func (b *backup) contents(m []any) error {
	p, err := b.local(text(at(m, 1)))
	if err != nil {
		return b.result(err)
	}
	out := map[string]any{}
	list, _ := os.ReadDir(p)
	for _, d := range list {
		st, err := d.Info()
		if err != nil {
			continue
		}
		kind := "DLFileTypeUnknown"
		if st.IsDir() {
			kind = "DLFileTypeDirectory"
		} else if st.Mode().IsRegular() {
			kind = "DLFileTypeRegular"
		}
		out[d.Name()] = map[string]any{"DLFileType": kind, "DLFileSize": uint64(st.Size()), "DLFileModificationDate": st.ModTime().UTC().Truncate(time.Second)}
	}
	return b.answer(0, "", out)
}

func (b *backup) move(m []any) error {
	list, _ := at(m, 1).(map[string]any)
	for from, x := range list {
		a, err := b.local(from)
		if err != nil {
			return err
		}
		to, err := b.local(text(x))
		if err != nil || to == b.root {
			return errors.Join(err, fs.ErrInvalid)
		}
		if err = os.RemoveAll(to); err != nil {
			return err
		}
		if err = os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err = os.Rename(a, to); err != nil {
			return err
		}
	}
	return nil
}

func (b *backup) remove(m []any) error {
	list, _ := at(m, 1).([]any)
	for _, x := range list {
		p, err := b.local(text(x))
		if err != nil || p == b.root {
			return errors.Join(err, fs.ErrInvalid)
		}
		if err = os.RemoveAll(p); err != nil {
			return err
		}
	}
	return nil
}

func (b *backup) copyItem(from, to string) error {
	a, err := b.local(from)
	if err != nil {
		return err
	}
	z, err := b.local(to)
	if err != nil {
		return err
	}
	st, err := os.Stat(a)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return os.CopyFS(z, os.DirFS(a))
	}
	in, err := os.Open(a)
	if err != nil {
		return err
	}
	defer in.Close()
	if err = os.MkdirAll(filepath.Dir(z), 0o755); err != nil {
		return err
	}
	out, err := os.Create(z)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

// hold 는 백업하는 동안 다른 프로그램(iTunes 등)이 같은 아이폰과 동기화하지 않게 자리를 맡고, 암호를 묻는 화면이 뜨는지 듣는다.
func (p *Phone) hold(ctx context.Context, news BackupNews, log func(string, ...any)) (release func()) {
	var notes *link
	if c, err := p.service("com.apple.mobile.notification_proxy"); err == nil {
		notes = newLink(c)
		go func() { <-ctx.Done(); c.Close() }()
		for _, n := range []string{"com.apple.LocalAuthentication.ui.presented", "com.apple.LocalAuthentication.ui.dismissed"} {
			_ = notes.write(map[string]any{"Command": "ObserveNotification", "Name": n}, false)
		}
		go func() {
			for {
				var m struct{ Command, Name string }
				if notes.read(&m) != nil {
					return
				}
				if m.Command == "RelayNotification" && news.Passcode != nil {
					switch m.Name {
					case "com.apple.LocalAuthentication.ui.presented":
						news.Passcode(true)
					case "com.apple.LocalAuthentication.ui.dismissed":
						news.Passcode(false)
					}
				}
			}
		}()
	}
	post := func(n string) {
		if notes != nil {
			_ = notes.write(map[string]any{"Command": "PostNotification", "Name": "com.apple.itunes-mobdev." + n}, false)
		}
	}
	files, err := p.Files(30 * time.Second)
	if err != nil {
		return func() {}
	}
	post("syncWillStart")
	handle, err := files.openLock("/com.apple.itunes.lock_sync")
	if err != nil {
		log("백업: 동기화 자리를 맡지 못함: %v", err)
		return func() { files.Close() }
	}
	post("syncLockRequest")
	for range 50 {
		if err = files.lock(handle, 2|4); err == nil {
			post("syncDidStart")
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			if err == nil {
				_ = files.lock(handle, 8|4)
				post("syncDidFinish")
			}
			files.CloseCall(handle)
			time.Sleep(50 * time.Millisecond)
			files.Close()
		})
	}
}

var booksFiles = []string{"ApertureAlbumPrefs", "IC-Info.sidb", "IC-Info.sidv", "PhotosFolderAlbums", "PhotosFolderName", "PhotosFolderPrefs", "VoiceMemos.plist", "iPhotoAlbumPrefs", "iTunesApplicationIDs", "iTunesPrefs", "iTunesPrefs.plist"}

// describe 는 백업의 겉표지(Info.plist)다. 복원하는 프로그램이 어느 아이폰의 백업인지, 어떤 앱이 있었는지를 여기서 읽는다.
func (p *Phone) describe(log func(string, ...any)) (map[string]any, error) {
	l, err := p.session()
	if err != nil {
		return nil, err
	}
	var all struct{ Value map[string]any }
	err = l.ask("GetValue", nil, &all)
	settings, least := struct{ Value map[string]any }{}, struct{ Value string }{}
	_ = l.ask("GetValue", map[string]any{"Domain": "com.apple.iTunes"}, &settings)
	_ = l.ask("GetValue", map[string]any{"Domain": "com.apple.mobile.iTunes", "Key": "MinITunesVersion"}, &least)
	l.c.Close()
	if err != nil {
		return nil, err
	}
	v := all.Value
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	out := map[string]any{"Build Version": v["BuildVersion"], "Device Name": v["DeviceName"], "Display Name": v["DeviceName"], "GUID": id, "Last Backup Date": time.Now().UTC().Truncate(time.Second),
		"Product Name": modelOf(v), "Product Type": v["ProductType"], "Product Version": v["ProductVersion"], "Serial Number": v["SerialNumber"], "Target Identifier": p.Device.UDID, "Target Type": "Device",
		"Unique Identifier": strings.ToUpper(p.Device.UDID), "iTunes Version": "12.13.0"}
	if least.Value != "" {
		out["iTunes Version"] = least.Value
	}
	if settings.Value != nil {
		out["iTunes Settings"] = settings.Value
	}
	for from, to := range map[string]string{"IntegratedCircuitCardIdentity": "ICCID", "InternationalMobileEquipmentIdentity": "IMEI", "MobileEquipmentIdentifier": "MEID", "PhoneNumber": "Phone Number"} {
		if v[from] != nil {
			out[to] = v[from]
		}
	}
	for k, x := range out {
		if x == nil {
			delete(out, k)
		}
	}
	apps, names := p.apps(log)
	out["Applications"], out["Installed Applications"] = apps, names
	if files, err := p.Files(20 * time.Second); err == nil {
		kept := map[string]any{}
		for _, n := range booksFiles {
			var b strings.Builder
			if files.ReadFile("/iTunes_Control/iTunes/"+n, 8<<20, &b, nil) == nil {
				kept[n] = []byte(b.String())
			}
		}
		out["iTunes Files"] = kept
		var b strings.Builder
		if files.ReadFile("/Books/iBooksData2.plist", 8<<20, &b, nil) == nil {
			out["iBooks Data 2"] = []byte(b.String())
		}
		files.Close()
	}
	return out, nil
}

func modelOf(v map[string]any) any {
	if s := text(v["MarketingName"]); s != "" {
		return s
	}
	return v["DeviceClass"]
}

// apps 는 설치된 앱의 목록이다. 복원할 때 아이폰이 이것을 보고 App Store 에서 앱을 다시 받는다.
func (p *Phone) apps(log func(string, ...any)) (map[string]any, []string) {
	out, names := map[string]any{}, []string{}
	c, err := p.service("com.apple.mobile.installation_proxy")
	if err != nil {
		log("백업: 앱 목록을 읽지 못함: %v", err)
		return out, names
	}
	defer c.Close()
	l := newLink(c)
	if l.write(map[string]any{"Command": "Browse", "ClientOptions": map[string]any{"ApplicationType": "User", "ReturnAttributes": []string{"CFBundleIdentifier", "ApplicationSINF", "iTunesMetadata"}}}, false) != nil {
		return out, names
	}
	var icons *link
	if ic, err := p.service("com.apple.springboardservices"); err == nil {
		defer ic.Close()
		icons = newLink(ic)
	}
	stuck := time.AfterFunc(2*time.Minute, func() { c.Close() })
	defer stuck.Stop()
	for {
		var m struct {
			Status, Error string
			CurrentList   []map[string]any
		}
		if err = l.read(&m); err != nil || m.Error != "" {
			log("백업: 앱 목록이 끊김: %v %s", err, m.Error)
			break
		}
		for _, a := range m.CurrentList {
			id := text(a["CFBundleIdentifier"])
			if id == "" {
				continue
			}
			names = append(names, id)
			if a["ApplicationSINF"] == nil || a["iTunesMetadata"] == nil {
				continue
			}
			one := map[string]any{"ApplicationSINF": a["ApplicationSINF"], "iTunesMetadata": a["iTunesMetadata"]}
			if icons != nil {
				var pic struct {
					Data []byte `plist:"pngData"`
				}
				if icons.write(map[string]any{"command": "getIconPNGData", "bundleId": id}, false) == nil && icons.read(&pic) == nil && len(pic.Data) > 0 {
					one["PlaceholderIcon"] = pic.Data
				} else {
					icons = nil
				}
			}
			out[id] = one
		}
		if m.Status == "Complete" {
			break
		}
	}
	return out, names
}
