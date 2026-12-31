package app

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"rsc.io/qr"

	"movebox/internal/apple"
	"movebox/internal/cloud"
	"movebox/internal/drive"
	"movebox/internal/outside"
	"movebox/internal/phone"
	"movebox/internal/signer"
)

// 아이폰 앱의 서버를 켜고 끈다. 옮기기 화면에서 고른 드라이브와 따로 정한다. USB 메모리로 잠깐 바꿨다고 앱에서 사진이 사라지면 안 되기 때문이다.

// CloudSettings 는 서버에 대해 기억할 것들이다.
type CloudSettings struct {
	On      bool              `json:"on"`
	Serial  string            `json:"serial"` // 서버로 쓰는 드라이브
	Label   string            `json:"label"`  // 빠져 있을 때 보여 줄 이름
	Bases   map[string]string `json:"bases"`  // 드라이브 → 그 안의 '무브박스' 폴더
	Port    int               `json:"port"`
	Outside bool              `json:"outside"`         // 밖에서도 사용
	Auto    bool              `json:"auto"`            // Windows 와 함께 시작
	Sleep   bool              `json:"sleep,omitempty"` // 켜 두는 동안에도 PC 가 절전에 들어가도 된다
	Wall    string            `json:"wall"`            // 방화벽을 열어 준 실행 파일
	Phones  []string          `json:"phones"`          // 케이블로 한 번이라도 꽂은 아이폰들
	Backups map[string]mark   `json:"backups"`         // 아이폰마다 마지막 전체 백업
	Quiet   bool              `json:"quiet,omitempty"` // 창을 닫아도 계속 켜져 있다고 이미 알렸는지
}

type mark struct {
	At   int64  `json:"at"`
	Size int64  `json:"size"`
	Name string `json:"name"`
}

// cloudInfo 는 화면에 보일 서버의 모습이다.
type cloudInfo struct {
	On      bool          `json:"on"`
	Drive   *drive.Drive  `json:"drive"` // 빠져 있으면 nil
	Label   string        `json:"label"`
	Folder  string        `json:"folder"`
	Phones  []cloud.Key   `json:"phones"`
	Ready   int           `json:"ready"` // 앱에서 볼 수 있는 사진 수
	Waiting int           `json:"waiting"`
	Outside outside.State `json:"outside"`
	WantOut bool          `json:"wantOut"`
	Backup  cloud.Backup  `json:"backup"`
	Auto    bool          `json:"auto"`
	Awake   bool          `json:"awake"` // 켜 두는 동안 PC 가 저절로 절전에 들어가지 않게 한다
	Wall    bool          `json:"wall"`
	Problem string        `json:"problem"`
	Pairing int           `json:"pairing"` // 새 아이폰이 연결될 때마다 늘어난다. 화면이 QR 을 닫는다
	Behind  bool          `json:"behind"`  // 지금 떠 있는 QR 을 옛 판의 앱이 찍었다
	Sending *cloud.Sent   `json:"sending"` // 아이폰으로 보내는 것. 없으면 nil
	At      []string      `json:"at"`      // 같은 Wi-Fi 에서 여는 자리
	Sign    signInfo      `json:"sign"`    // 앱의 사용 허가
}

var baseNames = [2]string{"무브박스", "MoveBox"}

// 서버가 쓰는 폴더들. 사진은 케이블로 옮길 때와 같은 폴더에 둔다.
var parts = map[string][2]string{
	"files":   {"파일", "Files"},
	"people":  {"연락처와 캘린더", "Contacts and Calendars"},
	"backups": {"아이폰 백업", "iPhone Backups"},
}

// pick 은 이미 있는 폴더를 먼저 쓰고, 없으면 지금 언어의 이름을 쓴다. 언어를 바꿔도 폴더가 둘로 갈라지지 않게 한다.
func pick(dir string, names [2]string, lang int) string {
	for _, n := range names {
		if st, err := os.Stat(filepath.Join(dir, n)); err == nil && st.IsDir() {
			return filepath.Join(dir, n)
		}
	}
	return filepath.Join(dir, names[lang])
}

// cloudPlaces 는 이 드라이브에서 서버가 쓸 자리들이다.
func cloudPlaces(d drive.Drive, s Settings) (cloud.Places, string) {
	base := s.Cloud.Bases[d.Serial]
	if base == "" {
		root := d.Root
		if d.System {
			root = filepath.Join(d.Root, drive.Own(d.Root))
		}
		base, _ = filepath.Rel(d.Root, pick(root, baseNames, s.index()))
	}
	full := filepath.Join(d.Root, base)
	return cloud.Places{Photos: filepath.Join(d.Root, folderOf(d, phone.IPhone, s)), Files: pick(full, parts["files"], s.index()), People: pick(full, parts["people"], s.index()), Inner: filepath.Join(full, ".movebox")}, base
}

// cloudHost 는 서버가 프로그램에 묻는 것에 답한다.
type cloudHost struct{ a *App }

func (h cloudHost) Name() string {
	if n, err := os.Hostname(); err == nil && n != "" {
		return n
	}
	return "PC"
}

func (h cloudHost) Lang() string {
	h.a.mu.Lock()
	defer h.a.mu.Unlock()
	return h.a.st.Settings.Lang
}

func (h cloudHost) Version() string                         { return Version }
func (h cloudHost) Stay()                                   { drive.Stay() }
func (h cloudHost) Log(f string, args ...any)               { h.a.log.Printf(f, args...) }
func (h cloudHost) Backup(ask cloud.BackupAsk) cloud.Backup { return h.a.backupAsked(ask) }

func (h cloudHost) Space() (total, free int64) {
	h.a.mu.Lock()
	d := h.a.serving
	h.a.mu.Unlock()
	if d == nil {
		return 0, 0
	}
	return drive.Space(d.Root)
}

func (h cloudHost) Behind() { h.a.set(func(s *state) { s.Cloud.Behind = true }) }

func (h cloudHost) Paired(name string) {
	h.a.set(func(s *state) { s.Cloud.Pairing++; s.Cloud.Behind = false })
	if h.a.desk != nil {
		h.a.desk.Attention()
	}
}

func (a *App) cloudHome() string {
	base, err := os.UserCacheDir()
	if err != nil {
		base = a.home
	}
	return filepath.Join(base, "MoveBox", "server")
}

// cloudOn 은 서버를 켠다.
func (a *App) cloudOn() error {
	a.mu.Lock()
	running, want := a.cloud != nil, a.st.Settings.Cloud
	a.mu.Unlock()
	if running {
		return nil
	}
	s, err := cloud.New(a.cloudHome(), cloudHost{a})
	if err != nil {
		return err
	}
	a.mu.Lock()
	if a.cloud != nil {
		a.mu.Unlock()
		s.Close()
		return nil
	}
	a.cloud = s
	a.mu.Unlock()
	a.cloudDrive()
	port, err := s.Open(want.Port)
	if err != nil {
		a.mu.Lock()
		a.cloud = nil
		a.mu.Unlock()
		return err
	}
	a.log.Printf("앱 서버를 엶: %d번 창구 · %s", port, strings.Join(cloud.Addresses(), ", "))
	s.Cable(apple.NewCable(a.log.Printf)) // 케이블로 꽂힌 아이폰의 앱은 Wi-Fi 대신 케이블로 온다
	gate := outside.New(filepath.Join(a.cloudHome(), "tailscale"), s.Serve, func(st outside.State) {
		s.Outside(st.Address)
		a.set(func(x *state) { x.Cloud.Outside = st })
	}, a.log.Printf)
	a.mu.Lock()
	a.gate = gate
	c := &a.st.Settings.Cloud
	c.On, c.Port = true, port
	a.st.Cloud.Problem = ""
	err = a.st.Settings.save(a.home)
	out := c.Outside
	a.mu.Unlock()
	if out {
		gate.Open()
	}
	if a.desk != nil {
		a.desk.Tray(true)
	}
	a.cloudLook()
	return err
}

// cloudOff 는 서버를 끈다. 드라이브의 파일은 그대로 둔다. leave 면 다음에 열 때 다시 켜진다.
func (a *App) cloudOff(leave bool) {
	a.mu.Lock()
	s, g := a.cloud, a.gate
	a.cloud, a.gate = nil, nil
	if !leave {
		a.st.Settings.Cloud.On = false
		_ = a.st.Settings.save(a.home)
	}
	a.mu.Unlock()
	if g != nil {
		g.Close(false)
	}
	if s != nil {
		s.Close()
		a.log.Printf("앱 서버를 닫음")
	}
	if !leave && !a.renewing() {
		if a.desk != nil {
			a.desk.Tray(false)
		}
		_ = setAuto("", false)
		a.mu.Lock()
		a.st.Settings.Cloud.Auto = false
		_ = a.st.Settings.save(a.home)
		a.mu.Unlock()
	}
	a.cloudLook()
}

// cloudDrive 는 서버로 쓰는 드라이브가 꽂혀 있는지 보고, 꽂히거나 빠지면 서버에 알린다.
func (a *App) cloudDrive() {
	a.mu.Lock()
	s, all := a.cloud, a.st.Drives
	c := &a.st.Settings.Cloud
	if c.Serial == "" && a.st.Drive != nil { // 처음 켤 때는 옮기기에 쓰던 드라이브로 시작한다
		c.Serial = a.st.Drive.Serial
	}
	i := slices.IndexFunc(all, func(d drive.Drive) bool { return d.Serial == c.Serial })
	before := a.serving
	if i < 0 {
		a.serving = nil
		a.mu.Unlock()
		if before != nil && s != nil {
			a.log.Printf("앱 서버의 드라이브가 빠짐: %s", before.Root)
			s.Use(cloud.Places{})
			s.Shelve(nil, nil)
		}
		a.cloudLook()
		return
	}
	d := all[i]
	set := a.st.Settings
	set.Cloud.Bases, set.Folders = maps.Clone(set.Cloud.Bases), maps.Clone(set.Folders)
	a.serving = &d
	a.mu.Unlock()
	if s == nil {
		a.cloudLook()
		return
	}
	places, base := cloudPlaces(d, set) // 디스크를 깨울 수 있어 자물쇠 밖에서 한다
	if before == nil || before.Root != d.Root || before.Serial != d.Serial {
		a.log.Printf("앱 서버의 드라이브: %s · 사진 %s · 그 밖 %s", describe(&d), places.Photos, base)
	}
	a.mu.Lock()
	c = &a.st.Settings.Cloud
	if c.Bases == nil {
		c.Bases = map[string]string{}
	}
	if label := d.Root; c.Bases[d.Serial] != base || c.Label != label {
		c.Bases[d.Serial], c.Label = base, label
		_ = a.st.Settings.save(a.home)
	}
	a.mu.Unlock()
	s.Use(places)
	s.Shelve(a.shelfOf(d, set), a.pictures())
	a.holdApp()
	a.cloudLook()
}

// cloudLook 은 화면에 보일 모습을 새로 한다.
func (a *App) cloudLook() {
	a.mu.Lock()
	s, d := a.cloud, a.serving
	c := a.st.Settings.Cloud
	a.mu.Unlock()
	info := cloudInfo{On: s != nil, Drive: d, Label: c.Label, Auto: c.Auto, Awake: !c.Sleep, Wall: c.Wall != "" && c.Wall == exe(), WantOut: c.Outside, Phones: []cloud.Key{}, At: []string{}}
	if d != nil {
		info.Folder = c.Bases[d.Serial]
		if total, free := drive.Space(d.Root); total > 0 {
			copied := *d
			copied.Total, copied.Free = total, free
			info.Drive = &copied
		}
	}
	if s != nil {
		if keys := s.Keys(); keys != nil {
			for i := range keys {
				keys[i].Name = modelName(keys[i].Name) // 앱은 모델 번호를 보낸다
			}
			info.Phones = keys
		}
		info.Ready, info.Waiting = s.Counted()
		info.At = cloud.Addresses()
		if info.Sending = s.Sending(); info.Sending != nil {
			info.Sending.To = modelName(info.Sending.To)
		}
	}
	info.Backup = a.backupNow()
	info.Sign = a.signShown()
	a.mu.Lock()
	if a.cloud != s { // 보는 사이에 켜거나 껐다. 옛 모습으로 덮으면 화면의 QR 이 닫힌다
		a.mu.Unlock()
		a.cloudLook()
		return
	}
	info.Outside, info.Problem, info.Pairing, info.Behind = a.st.Cloud.Outside, a.st.Cloud.Problem, a.st.Cloud.Pairing, a.st.Cloud.Behind
	a.st.Cloud = info
	a.mu.Unlock()
}

func (a *App) watchCloud() {
	var stayed time.Time
	for a.sleep(1500 * time.Millisecond) {
		a.mu.Lock()
		on, open, awake := a.cloud != nil, a.cloudSeen, !a.st.Settings.Cloud.Sleep
		a.mu.Unlock()
		if on && awake && time.Since(stayed) > 20*time.Second { // 밤에 충전하는 아이폰이 언제든 연결할 수 있게
			drive.Stay()
			stayed = time.Now()
		}
		if on || time.Since(open) < 5*time.Second {
			a.holdApp()
			a.cloudLook()
		}
	}
}

type cloudAsk struct {
	Do    string        `json:"do"`
	Root  string        `json:"root"`
	ID    string        `json:"id"`
	On    bool          `json:"on"`
	Email string        `json:"email"`
	Pass  string        `json:"pass"`  // Apple 계정의 암호. 도우미에게 넘기기만 한다
	Reply signer.Answer `json:"reply"` // 확인 번호를 묻는 말의 대답
}

func (a *App) cloudDo(in cloudAsk) error {
	a.mu.Lock()
	s, g := a.cloud, a.gate
	a.mu.Unlock()
	switch in.Do {
	case "look":
		a.mu.Lock()
		a.cloudSeen = time.Now()
		a.mu.Unlock()
	case "on":
		if err := a.cloudOn(); err != nil {
			a.set(func(s *state) { s.Cloud.Problem = "open" })
			return err
		}
		a.wall(false)
	case "off":
		a.cloudOff(false)
	case "drive":
		a.mu.Lock()
		i := slices.IndexFunc(a.st.Drives, func(d drive.Drive) bool { return d.Root == in.Root })
		if i < 0 {
			a.mu.Unlock()
			return errors.New("그 드라이브가 없음")
		}
		a.st.Settings.Cloud.Serial = a.st.Drives[i].Serial
		err := a.st.Settings.save(a.home)
		a.mu.Unlock()
		a.cloudDrive()
		return err
	case "forget":
		if s != nil {
			if err := s.Forget(in.ID); err != nil {
				return err
			}
		}
	case "outside":
		a.mu.Lock()
		a.st.Settings.Cloud.Outside = in.On
		err := a.st.Settings.save(a.home)
		a.mu.Unlock()
		if g != nil {
			if in.On {
				g.Open()
			} else {
				go g.Close(false)
			}
		}
		return err
	case "visit": // 로그인하거나 허용하는 화면을 브라우저로 연다
		if g != nil {
			if u := g.State().URL; strings.HasPrefix(u, "https://login.tailscale.com/") {
				return openURL(u)
			}
		}
		return errors.New("열 주소가 없음")
	case "auto":
		if err := setAuto(exe(), in.On); err != nil {
			return err
		}
		a.mu.Lock()
		a.st.Settings.Cloud.Auto = in.On
		err := a.st.Settings.save(a.home)
		a.mu.Unlock()
		a.cloudLook()
		return err
	case "awake":
		a.mu.Lock()
		a.st.Settings.Cloud.Sleep = !in.On
		err := a.st.Settings.save(a.home)
		a.mu.Unlock()
		a.cloudLook()
		return err
	case "wall":
		a.wall(true)
	case "open":
		a.mu.Lock()
		d, base := a.serving, ""
		if d != nil {
			base = filepath.Join(d.Root, a.st.Settings.Cloud.Bases[d.Serial])
		}
		a.mu.Unlock()
		return openFolder(base)
	case "unsend": // 아직 가지 않은 것을 보내지 않는다. 다 끝난 뒤에는 알림을 치운다
		if s != nil {
			s.Unsend()
		}
	case "backup":
		if b := a.backupAsked(cloud.BackupAsk{Do: "start"}); b.State == "failed" {
			a.cloudLook()
			return nil
		}
	case "stopbackup":
		a.backupAsked(cloud.BackupAsk{Do: "stop"})
	case "restore":
		return a.offerRestore()
	case "signin":
		return a.signIn(in.Email, in.Pass)
	case "signcode":
		return a.signAnswer(in.Reply)
	case "signstop":
		a.signLeave()
	case "signout":
		return a.signOut()
	case "renew":
		a.signNow(in.On)
	default:
		return errors.New("모르는 일")
	}
	a.cloudLook()
	return nil
}

// wall 은 Windows 방화벽이 아이폰의 연결을 막지 않게 한다. Windows 가 사용자에게 한 번 묻는다.
func (a *App) wall(again bool) {
	a.mu.Lock()
	port, done := a.st.Settings.Cloud.Port, a.st.Settings.Cloud.Wall == exe()
	a.mu.Unlock()
	if done && !again || port == 0 {
		return
	}
	go func() {
		ok, how := openWall(exe())
		a.log.Printf("방화벽: %v %s", ok, how)
		a.mu.Lock()
		if a.st.Settings.Cloud.Wall = ""; ok {
			a.st.Settings.Cloud.Wall = exe()
		}
		_ = a.st.Settings.save(a.home)
		a.mu.Unlock()
		a.cloudLook()
	}()
}

// Stays 는 창을 닫아도 계속 켜 둘지 본다. 아이폰 앱의 서버를 켰거나 앱을 알아서 연장하기로 했을 때다.
func (a *App) Stays() bool {
	a.mu.Lock()
	open := a.cloud != nil
	a.mu.Unlock()
	return open || a.renewing()
}

// renewing 은 아이폰 앱을 알아서 연장하기로 했는지 본다.
func (a *App) renewing() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.st.Settings.Sign.On && a.sign.help.Ready()
}

// Wanted 는 창 없이도 할 일이 있는지 본다. Windows 와 함께 시작할 때 쓴다.
func (a *App) Wanted() bool {
	a.mu.Lock()
	on := a.st.Settings.Cloud.On
	a.mu.Unlock()
	return on || a.renewing()
}

// CloudFirstHide 는 창을 처음 숨기는 것인지 보고 기억한다. 처음 한 번만 알려 준다.
func (a *App) CloudFirstHide() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.st.Settings.Cloud.Quiet {
		return false
	}
	a.st.Settings.Cloud.Quiet = true
	_ = a.st.Settings.save(a.home)
	return true
}

// qrCode 는 새 연결 글과 그 QR 이다. 부를 때마다 앞의 것은 못 쓰게 된다.
func (a *App) qrCode(w http.ResponseWriter, _ *http.Request) {
	a.mu.Lock()
	s := a.cloud
	a.mu.Unlock()
	if s == nil {
		http.Error(w, "서버가 꺼져 있음", http.StatusConflict)
		return
	}
	link, err := s.Link()
	if err != nil {
		reply(w, nil, err)
		return
	}
	a.set(func(s *state) { s.Cloud.Behind = false })
	code, err := qr.Encode(link, qr.L)
	if err != nil {
		reply(w, nil, err)
		return
	}
	var b strings.Builder
	for y := range code.Size {
		for x := 0; x < code.Size; x++ {
			if !code.Black(x, y) {
				continue
			}
			n := 1
			for x+n < code.Size && code.Black(x+n, y) {
				n++
			}
			b.WriteString("M" + itoa(x) + " " + itoa(y) + "h" + itoa(n) + "v1h-" + itoa(n) + "z")
			x += n
		}
	}
	body, err := json.Marshal(map[string]any{"size": code.Size, "path": b.String(), "link": link})
	reply(w, body, err)
}
