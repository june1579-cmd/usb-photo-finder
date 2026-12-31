package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"movebox/internal/apple"
	"movebox/internal/cloud"
	"movebox/internal/fakephone"
	"movebox/internal/signer"
)

// 시험 프로그램이 도우미 노릇도 한다. MOVEBOX_AS_SIGNER 를 넣어 다시 부르면 가짜 도우미가 된다.
func TestMain(m *testing.M) {
	if os.Getenv("MOVEBOX_AS_SIGNER") != "" {
		os.Exit(fakephone.Signer(os.Getenv("MOVEBOX_FAKE_SIGNER"), os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}

type testDesk struct {
	mu   sync.Mutex
	told []string
}

func (*testDesk) PickFolder(string, string) string  { return "" }
func (*testDesk) PickFiles(string, string) []string { return nil }
func (*testDesk) Title(string)                      {}
func (*testDesk) Attention()                        {}
func (*testDesk) Paint(uint8, uint8, uint8)         {}
func (*testDesk) Tray(bool)                         {}
func (d *testDesk) Tell(head, _ string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.told = append(d.told, head)
	return true
}

type signRig struct {
	*testing.T
	a     *App
	p     *fakephone.Phone
	d     *testDesk
	store string
}

const udid = fakephone.UDID

func newSignRig(t *testing.T) *signRig {
	t.Helper()
	r := &signRig{T: t, d: &testDesk{}, store: t.TempDir()}
	var err error
	if r.p, err = fakephone.Start(t.TempDir(), "127.0.0.1:0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.p.Close)
	cache, err := os.MkdirTemp("", "movebox-cache") // 프로그램이 멈출 때 쓸 파일을 끝까지 열어 두므로, Windows 에서는 시험이 끝나기 전에 지울 수 없다
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(cache) })
	for _, k := range []string{"XDG_CACHE_HOME", "LocalAppData", "HOME"} {
		t.Setenv(k, cache)
	}
	t.Setenv("USBMUXD_SOCKET_ADDRESS", r.p.Address())
	t.Setenv("MOVEBOX_AS_SIGNER", "1")
	t.Setenv("MOVEBOX_FAKE_SIGNER", r.store)
	signer.Program = os.Args[0]
	t.Cleanup(func() { signer.Program = "" })
	r.a = New(t.TempDir())
	r.a.desk = r.d
	t.Cleanup(func() {
		if t.Failed() {
			b, _ := os.ReadFile(filepath.Join(r.a.home, "movebox_log.txt"))
			t.Logf("%s", b)
		}
	})
	return r
}

func (r *signRig) put(name, text string) {
	r.Helper()
	if err := os.WriteFile(filepath.Join(r.store, name), []byte(text), 0o600); err != nil {
		r.Fatal(err)
	}
}

// calls 는 도우미에게 지금까지 시킨 일이다. 읽고 나면 지운다.
func (r *signRig) calls() string {
	b, _ := os.ReadFile(filepath.Join(r.store, "calls"))
	_ = os.Remove(filepath.Join(r.store, "calls"))
	return strings.Join(strings.Fields(string(b)), " ")
}

// ipa 는 무브박스 옆에 앱 파일을 둔다.
func (r *signRig) ipa(version, build string) {
	r.Helper()
	if err := fakephone.MakeIPA(filepath.Join(r.a.dir, appFile), version+"."+build); err != nil {
		r.Fatal(err)
	}
}

func (r *signRig) wait(what string, f func(x signInfo) bool) signInfo {
	r.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if x := r.a.signShown(); f(x) {
			return x
		}
	}
	x := r.a.signShown()
	r.Fatalf("%s: 기다려도 안 됨 %+v %+v", what, x, x.Login)
	return x
}

func idle(x signInfo) bool { return x.Busy == "" && x.Login == nil }

// signed 는 로그인해 둔 것으로 하고, 아이폰을 새로 살피게 한다.
func (r *signRig) signed() {
	r.put("account", fakephone.SignerEmail)
	r.a.st.Settings.Sign.On = true
	r.fresh()
}

func (r *signRig) fresh() {
	r.a.sign.set(func(j *signJob) { j.tries, j.problem = nil, "" })
	r.a.set(func(s *state) { s.Settings.Sign.Phones = nil })
}

func (r *signRig) left() time.Duration { return time.Until(r.p.Opens(fakephone.AppID)) }

func (r *signRig) days(want float64, what string) {
	r.Helper()
	if got := r.left().Hours() / 24; got < want-.1 || got > want+.1 {
		r.Errorf("%s: %.2f일 남음, %.2f일이어야 함", what, got, want)
	}
}

const hours = time.Hour

func TestSignIn(t *testing.T) {
	r := newSignRig(t)
	r.p.Install("2026.12.31.27", 150*hours, "cert-1")
	r.a.signTick()
	if x := r.a.signShown(); x.On || !x.Known || !x.Has || !x.Can || r.calls() != "" {
		t.Fatalf("로그인하기 전 %+v", x)
	}
	try := func(email, pass string) {
		if err := r.a.signIn(email, pass); err != nil {
			t.Fatal(err)
		}
	}
	try("someone@movebox.invalid", "wrong-password")
	if x := r.wait("틀린 암호", func(x signInfo) bool { return x.Login != nil && x.Login.Step == "" }); x.Login.Problem != "password" || x.Login.Code != -20101 || x.On {
		t.Fatalf("%+v", x.Login)
	}
	asked := func(x signInfo) bool { return x.Login != nil && x.Login.Step == "code" }
	try(" "+fakephone.SignerEmail+" ", "right")
	if err := r.a.signIn(fakephone.SignerEmail, "right"); err == nil {
		t.Error("로그인하는 중에 또 로그인함")
	}
	if x := r.wait("확인 번호", asked); x.Login.SMS || len(x.Login.Numbers) != 1 || x.Login.Numbers[0].Text != "•••-••••-••12" || x.Login.Wrong != "" {
		t.Fatalf("%+v", x.Login)
	}
	_ = r.a.signAnswer(signer.Answer{SMS: 1})
	r.wait("문자로 받기", func(x signInfo) bool { return asked(x) && x.Login.SMS })
	_ = r.a.signAnswer(signer.Answer{Code: "111111"})
	r.wait("틀린 번호", func(x signInfo) bool { return asked(x) && x.Login.Wrong != "" })
	r.a.signLeave()
	if x := r.wait("그만두기", idle); x.On || x.Problem != "" {
		t.Fatalf("%+v", x)
	}
	try(fakephone.SignerEmail, "right")
	r.wait("확인 번호", asked)
	_ = r.a.signAnswer(signer.Answer{Code: "123456"})
	x := r.wait("로그인하면 바로 연장한다", func(x signInfo) bool { return idle(x) && x.On && time.Until(time.Unix(x.Until, 0)) > 160*hours })
	r.days(7, "로그인한 뒤")
	if x.Account != "m***e@movebox.invalid" || x.Problem != "" || r.p.Has() != "2026.12.31.27" {
		t.Errorf("%+v %s", x, r.p.Has())
	}
	if got := r.calls(); got != "login login login renew" {
		t.Error("시킨 일:", got)
	}
	// 암호와 계정은 어디에도 남지 않는다
	r.a.log.Printf("끝")
	for _, dir := range []string{r.a.home, os.Getenv("XDG_CACHE_HOME")} {
		_ = filepath.WalkDir(dir, func(name string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if b, _ := os.ReadFile(name); strings.Contains(string(b), "right") || strings.Contains(string(b), fakephone.SignerEmail) || strings.Contains(string(b), "wrong-password") {
					t.Error("암호나 계정이 남음:", name)
				}
			}
			return nil
		})
	}
	b, _ := json.Marshal(r.a.signShown())
	if strings.Contains(string(b), fakephone.SignerEmail) {
		t.Error("화면에 계정이 다 보임", string(b))
	}
	if s := (cloudHost{r.a}).Signed(udid); s == nil || s.App != fakephone.AppID || s.Until != r.p.Opens(fakephone.AppID).Unix() || !s.Auto {
		t.Error("앱에 알려 줄 기한", s)
	}
	if s := (cloudHost{r.a}).Signed("다른 아이폰"); s != nil {
		t.Error("모르는 아이폰의 기한", s)
	}
	if err := r.a.signOut(); err != nil || r.a.signShown().On || r.a.st.Settings.Sign.Account != "" || r.calls() != "logout" {
		t.Error("로그인 지우기", err, r.a.signShown())
	}
}

func TestRenewByCable(t *testing.T) {
	r := newSignRig(t)
	r.p.Install("2026.12.31.27", 100*hours, "cert-1")
	r.signed()
	r.a.signTick()
	if got := r.calls(); got != "" {
		t.Error("아직 때가 아닌데 시킴:", got)
	}
	r.p.Install("2026.12.31.27", 70*hours, "cert-1")
	r.fresh()
	r.a.signTick()
	r.days(7, "사흘이 남지 않았을 때")
	if got := r.calls(); got != "renew" || r.p.Has() != "2026.12.31.27" {
		t.Error("시킨 일:", got, r.p.Has())
	}
	r.a.signTick()
	if got := r.calls(); got != "" {
		t.Error("연장한 뒤에 또 시킴:", got)
	}
	// 기한이 지나 아이폰이 허가를 치워 버려도, 적어 둔 인증서를 보고 허가만 다시 넣는다
	r.p.Set(func(p *fakephone.Phone) { p.Permits = nil })
	r.a.sign.set(func(j *signJob) { j.tries = nil })
	r.a.signTick()
	r.days(7, "허가가 없어진 뒤")
	if got := r.calls(); got != "renew" {
		t.Error("시킨 일:", got)
	}
	// 앱을 지웠으면 아무 일도 하지 않는다
	r.p.Install("", 0, "")
	r.a.sign.set(func(j *signJob) { j.tries = nil })
	r.a.signTick()
	if x := r.a.signShown(); x.Has || r.calls() != "" {
		t.Errorf("앱을 지운 뒤 %+v", x)
	}
}

// near 는 이 아이폰의 앱이 Wi-Fi 로 다녀간 것으로 한다.
func (r *signRig) near(age time.Duration) {
	r.Helper()
	home := r.a.cloudHome()
	_ = os.MkdirAll(home, 0o700)
	b, _ := json.Marshal(map[string]any{"server": "x", "keys": []cloud.Key{{ID: "MB1", Secret: "s", Name: "iPhone14,2", Device: "d", Way: "lan", Near: "127.0.0.1", Phone: udid, Seen: time.Now().Add(-age).Unix(), Made: 1}}})
	if err := os.WriteFile(filepath.Join(home, "keys.json"), b, 0o600); err != nil {
		r.Fatal(err)
	}
	s, err := cloud.New(home, cloudHost{r.a})
	if err != nil {
		r.Fatal(err)
	}
	r.a.mu.Lock()
	r.a.cloud = s
	r.a.mu.Unlock()
}

func TestRenewByAir(t *testing.T) {
	r := newSignRig(t)
	port, err := r.p.Air()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { apple.LockdownPort = 62078 })
	r.p.Install("2026.12.31.27", 40*hours, "cert-1")
	r.signed()
	d, _ := apple.Devices()
	p, err := apple.Open(d[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.a.signLook(p); err != nil {
		t.Fatal(err)
	}
	r.p.Unplug()
	r.p.Set(func(p *fakephone.Phone) { p.Wireless = true })
	apple.LockdownPort = port
	// 앱이 다녀간 적이 없으면 부를 곳이 없다. 이틀이 남지 않았으므로 알린다
	r.a.signTick()
	r.a.signTick()
	if got := r.calls(); got != "" {
		t.Error("닿지 못하는데 Apple 에 물음:", got)
	}
	warned := len(r.d.told)
	if h := time.Now().Hour(); h >= 8 && h < 22 && (warned != 1 || r.d.told[0] != r.a.Say("signSoon")) {
		t.Error("알림:", r.d.told)
	}
	r.near(time.Minute)
	r.a.signTick()
	r.days(7, "Wi-Fi 로")
	if got := r.calls(); got != "renew" {
		t.Error("시킨 일:", got)
	}
	// 오래전에 다녀갔으면 이따금만 불러 본다
	r.p.Install("2026.12.31.27", 40*hours, "cert-1")
	r.a.set(func(s *state) {
		x := s.Settings.Sign.Phones[udid]
		x.Until = time.Now().Add(40 * hours).Unix()
		s.Settings.Sign.Phones[udid] = x
	})
	r.near(5 * hours)
	r.p.Set(func(p *fakephone.Phone) { p.Wireless = false })
	r.a.signTick()
	r.p.Set(func(p *fakephone.Phone) { p.Wireless = true })
	r.a.signTick()
	if got := r.calls(); got != "" {
		t.Error("방금 불러 보았는데 또 부름:", got)
	}
	r.a.sign.set(func(j *signJob) { j.tries = nil })
	r.a.signTick()
	r.days(7, "오래전에 다녀간 자리로")
	r.calls()

	// 인증서가 바뀌었으면 허가만으로는 되지 않는다. 케이블을 기다리고, Apple 에 거듭 묻지 않는다
	r.ipa("2026.12.31", "27")
	r.p.Install("2026.12.31.27", 40*hours, "cert-1")
	r.put("cert", "cert-2")
	r.a.set(func(s *state) {
		x := s.Settings.Sign.Phones[udid]
		x.Until = time.Now().Add(40 * hours).Unix()
		s.Settings.Sign.Phones[udid] = x
	})
	r.near(time.Minute)
	for range 3 {
		r.a.signTick()
		r.a.sign.set(func(j *signJob) { j.try(udid).next = time.Time{} })
	}
	if x := r.a.signShown(); x.Problem != "wire" || r.calls() != "renew" {
		t.Errorf("%+v", x)
	}
	if r.left() > 41*hours {
		t.Error("맞지 않는 허가를 넣음")
	}
	apple.LockdownPort = 62078
	r.p.Set(func(p *fakephone.Phone) { p.Plugged = true })
	r.a.signTick()
	r.days(7, "케이블로 다시 넣은 뒤")
	if x := r.a.signShown(); x.Problem != "" || r.calls() != "install" {
		t.Errorf("%+v", x)
	}
}

func TestNewVersion(t *testing.T) {
	r := newSignRig(t)
	r.p.Install("2026.12.31.27", 150*hours, "cert-1")
	r.ipa("2026.12.31", "28")
	r.a.signTick()
	if x := r.a.signShown(); x.Fresh != "2026.12.31.28" || r.calls() != "" {
		t.Fatalf("켜지 않았을 때 %+v", x)
	}
	r.signed()
	r.near(30 * time.Second) // 앱을 쓰고 있다
	r.a.signTick()
	if got := r.calls(); got != "" {
		t.Error("쓰고 있는 앱을 바꿈:", got)
	}
	r.near(time.Hour)
	r.a.signTick()
	if x := r.a.signShown(); r.p.Has() != "2026.12.31.28" || x.Fresh != "" || r.calls() != "install" {
		t.Errorf("새 판을 넣지 않음 %s %+v", r.p.Has(), x)
	}
	r.days(7, "새 판을 넣은 뒤")

	// 새 판을 넣지 못해도 허가는 따로 연장한다. 같은 판을 스스로 거듭 넣지 않는다
	r.p.Install("2026.12.31.28", 60*hours, "cert-1")
	r.ipa("2027.01.02", "31")
	r.put("fail", "install certs")
	r.fresh()
	r.a.signTick()
	r.days(7, "새 판을 넣지 못했을 때")
	if x := r.a.signShown(); r.p.Has() != "2026.12.31.28" || x.Problem != "certs" || r.calls() != "install renew" {
		t.Errorf("%s %+v", r.p.Has(), x)
	}
	r.a.signTick()
	if got := r.calls(); got != "" {
		t.Error("거듭 넣음:", got)
	}
	// 사용자가 옛 인증서를 정리하라고 하면 넣는다
	r.a.signNow(true)
	r.wait("정리하고 넣기", func(x signInfo) bool { return idle(x) && x.Problem == "" && x.Fresh == "" })
	if r.p.Has() != "2027.01.02.31" || r.calls() != "install" {
		t.Error(r.p.Has())
	}
	// 아이폰의 앱이 더 새것이면 옛것을 넣지 않는다
	r.ipa("2026.12.31", "28")
	r.put("fail", "")
	r.put("cert", "cert-3")
	r.a.signNow(false)
	if x := r.wait("옛 파일", idle); x.Problem != "ipa" || r.p.Has() != "2027.01.02.31" {
		t.Errorf("%s %+v", r.p.Has(), x)
	}
}

// 새 판을 넣지 못하면 쉬었다가 다시 넣어 본다. 세 번 안 되면 사용자가 누를 때까지 그만둔다.
func TestNewVersionAgain(t *testing.T) {
	r := newSignRig(t)
	r.p.Install("2026.12.31.27", 150*hours, "cert-1")
	r.ipa("2026.12.31", "28")
	r.signed()
	r.p.Set(func(p *fakephone.Phone) { p.RefuseInstall = "ApplicationVerificationFailed" })
	for i, want := range []string{"install", "install", "install", "", ""} {
		r.a.signTick()
		r.a.signTick()
		if got := r.calls(); got != want {
			t.Errorf("%d번째: 시킨 일 %q, %q 이어야 함", i+1, got, want)
		}
		r.a.sign.set(func(j *signJob) { j.try(udid).rest = time.Time{} })
	}
	if x := r.a.signShown(); x.Problem != "phone" || r.p.Has() != "2026.12.31.27" {
		t.Errorf("%s %+v", r.p.Has(), x)
	}
	r.p.Set(func(p *fakephone.Phone) { p.RefuseInstall = "" })
	r.a.signNow(false)
	r.wait("누르면 다시 넣는다", func(x signInfo) bool { return idle(x) && x.Fresh == "" && x.Problem == "" })
}

// 앱을 무엇으로 서명했는지 확실하지 않으면, 케이블로 꽂혀 있을 때는 앱을 다시 넣는다. 기한이 지난 허가는 치운다.
func TestCertificates(t *testing.T) {
	r := newSignRig(t)
	expired := fakephone.MakePermit(fakephone.AppID, fakephone.SignerTeam, udid, time.Now().Add(-50*hours), "cert-1")
	other := fakephone.MakePermit("com.example.other", fakephone.SignerTeam, udid, time.Now().Add(-50*hours), "cert-1")
	r.p.Install("2026.12.31.27", 60*hours, "cert-1 cert-2")
	r.p.Set(func(p *fakephone.Phone) { p.Permits = append(p.Permits, expired, other) })
	r.signed()
	r.put("cert", "cert-1 cert-2 cert-3")
	r.a.signTick()
	r.days(7, "인증서가 모두 들어 있을 때")
	if n := len(r.p.Permits); r.calls() != "renew" || n != 3 { // 앞의 것, 새것, 다른 앱의 것
		t.Error("허가의 수", n)
	}
	// 하나만 겹친다. 앱 파일이 없으면 허가만, 있으면 앱을 다시 넣는다
	again := func(certs string) {
		r.p.Install("2026.12.31.27", 60*hours, "cert-1 cert-2")
		r.fresh()
		r.put("cert", certs)
	}
	again("cert-2 cert-3")
	r.a.signTick()
	if got := r.calls(); got != "renew" {
		t.Error("앱 파일이 없을 때:", got)
	}
	if x := r.a.st.Settings.Sign.Phones[udid]; len(strings.Fields(x.Cert)) != 1 {
		t.Error("겹치는 것만 남기지 않음", x.Cert)
	}
	r.ipa("2026.12.31", "27")
	again("cert-2 cert-3")
	r.a.signTick()
	r.days(7, "하나만 겹칠 때")
	if got := r.calls(); got != "renew install" {
		t.Error("앱 파일이 있을 때:", got)
	}
	// 처음 보는 앱인데 허가가 이미 없어졌다
	again("cert-1")
	r.p.Set(func(p *fakephone.Phone) { p.Permits = nil })
	r.a.signTick()
	if got := r.calls(); got != "renew install" || r.left() < 160*hours {
		t.Error("허가가 없는 앱:", got, r.left())
	}
	// Apple 이 전과 같은 기한을 주면 되었다고 하지 않고, 나중에 새로 받아 본다
	r.put("days", "2")
	again("cert-1 cert-2")
	r.a.signTick()
	if x := r.a.signShown(); x.Problem != "same" || r.calls() != "renew" || r.left() > 61*hours {
		t.Errorf("%+v", x)
	}
	r.put("days", "7")
	r.a.sign.set(func(j *signJob) { j.try(udid).next = time.Time{} })
	r.a.signTick()
	r.days(7, "나중에 다시 받은 뒤")
	if got := r.calls(); got != "renew" {
		t.Error("시킨 일:", got)
	}
}

func TestSignTrouble(t *testing.T) {
	r := newSignRig(t)
	r.signed()
	again := func() {
		r.p.Set(func(p *fakephone.Phone) { p.RefusePermit, p.RefuseInstall, p.IsLocked, p.Trusted = 0, "", false, true })
		r.p.Install("2026.12.31.27", 60*hours, "cert-1")
		r.fresh()
		r.put("fail", "")
		r.calls()
		r.d.told = nil
	}
	next := func() time.Duration {
		var n time.Time
		r.a.sign.set(func(j *signJob) { n = j.try(udid).next })
		return time.Until(n)
	}
	for _, x := range []struct {
		name, fail, kind string
		set              func(p *fakephone.Phone)
		calls            string
		from, to         time.Duration // 다시 해 볼 때까지
		told             bool
	}{
		{"인터넷", "renew net", "net", nil, "renew", 29 * time.Minute, 31 * time.Minute, false},
		{"로그인이 끝남", "renew login", "login", nil, "renew", 900 * hours, 1100 * hours, true},
		{"앱 수를 넘음", "renew apps", "apps", nil, "renew", 11 * hours, 13 * hours, false},
		{"Apple 이 거절", "renew apple", "apple", nil, "renew", 29 * time.Minute, 31 * time.Minute, false},
		{"애플이 막음", "", "banned", func(p *fakephone.Phone) { p.RefusePermit = -402620380 }, "renew", 900 * hours, 1100 * hours, true},
		{"아이폰이 받지 않고 앱 파일도 없음", "", "ipa", func(p *fakephone.Phone) { p.RefusePermit = -402653103 }, "renew", 900 * hours, 1100 * hours, true},
	} {
		again()
		r.put("fail", x.fail)
		if x.set != nil {
			r.p.Set(x.set)
		}
		r.a.signTick()
		r.a.signTick()
		shown := r.a.signShown()
		if got := r.calls(); shown.Problem != x.kind || got != x.calls || next() < x.from || next() > x.to || (len(r.d.told) == 1) != x.told {
			t.Errorf("%s: %+v, 시킨 일 %s, %v 뒤에 다시, 알림 %v", x.name, shown, got, next(), r.d.told)
		}
		if r.left() > 61*hours {
			t.Error(x.name, "연장됨")
		}
	}
	// 거듭 실패하면 사이가 길어진다
	again()
	r.put("fail", "renew net")
	for _, want := range []time.Duration{30 * time.Minute, hours, 2 * hours, 4 * hours, 6 * hours, 6 * hours} {
		r.a.sign.set(func(j *signJob) { j.try(udid).next = time.Time{} })
		r.a.signTick()
		if d := next() - want; d > time.Second || d < -time.Minute {
			t.Errorf("다시 해 볼 때 %v, %v 이어야 함", next(), want)
		}
	}
	// 아이폰이 새 허가를 받지 않으면 앱을 다시 넣는다
	again()
	r.ipa("2026.12.31", "27")
	r.p.Set(func(p *fakephone.Phone) { p.RefusePermit = -402653103 })
	r.a.signTick()
	r.days(7, "앱을 다시 넣은 뒤")
	if got := r.calls(); got != "renew install" {
		t.Error("시킨 일:", got)
	}
	// 신뢰하지 않으면 사용자가 눌렀을 때에만 말한다
	again()
	r.a.signTick()
	r.calls()
	again()
	r.a.set(func(s *state) {
		s.Settings.Sign.Phones = map[string]signedApp{udid: {App: fakephone.AppID, Until: time.Now().Add(60 * hours).Unix(), Version: "2026.12.31.27"}}
	})
	r.p.Set(func(p *fakephone.Phone) { p.Trusted = false })
	r.a.signTick()
	if x := r.a.signShown(); x.Problem != "" || r.calls() != "" {
		t.Errorf("%+v", x)
	}
	r.a.signNow(false)
	if x := r.wait("신뢰", idle); x.Problem != "trust" {
		t.Errorf("%+v", x)
	}
	r.p.Unplug()
	r.a.signNow(false)
	if x := r.wait("케이블", idle); x.Problem != "cable" {
		t.Errorf("%+v", x)
	}
}

func TestFirstInstall(t *testing.T) {
	r := newSignRig(t)
	r.p.Install("", 0, "")
	r.a.signTick()
	r.signed()
	r.a.signTick()
	if x := r.a.signShown(); x.Has || r.calls() != "" {
		t.Errorf("시키지 않았는데 넣음 %+v", x)
	}
	r.a.signNow(false)
	if x := r.wait("앱 파일이 없음", idle); x.Problem != "ipa" {
		t.Errorf("%+v", x)
	}
	r.ipa("2026.12.31", "28")
	r.a.signNow(false)
	x := r.wait("앱 넣기", func(x signInfo) bool { return idle(x) && x.Has })
	r.days(7, "처음 넣은 뒤")
	if x.Problem != "" || r.p.Has() != "2026.12.31.28" || r.calls() != "install" {
		t.Errorf("%+v", x)
	}
}

func TestCompare(t *testing.T) {
	list := []string{"2026.12.31.28", "2026.12.31.9", "2027.01.02.3", "2026.12.31.27", "2026.2.1.100"}
	slices.SortFunc(list, compare)
	if got := strings.Join(list, " "); got != "2026.2.1.100 2026.12.31.9 2026.12.31.27 2026.12.31.28 2027.01.02.3" {
		t.Error(got)
	}
	if (ipa{}).newer("1") || (ipa{Version: "2"}).newer("") || !(ipa{Version: "2"}).newer("1") {
		t.Error("새것인지")
	}
}
