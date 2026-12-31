package app

import (
	"archive/zip"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"howett.net/plist"

	"movebox/internal/apple"
	"movebox/internal/cloud"
	"movebox/internal/signer"
)

// 아이폰 앱의 사용 허가를 알아서 연장한다.
//
// 무료 Apple 계정으로 넣은 앱은 7일 동안만 열린다. 기한 사흘 전부터, 케이블로 꽂혀 있거나 같은 Wi-Fi 에 있는 아이폰에 새 허가만 넣는다. 앱은 건드리지 않는다.
// 앱을 케이블로 다시 넣는 것은 두 때뿐이다. 앱을 서명한 인증서가 바뀌어 허가만으로는 열 수 없을 때와, 이 폴더의 MoveBox.ipa 가 아이폰의 앱보다 새 판일 때다.

const (
	appHead = "app.movebox.personal"
	appName = "MoveBox"     // 앱의 번호를 새로 만들 때 쓰는 이름. 앱을 서명할 때 쓴 이름과 같다
	appFile = "MoveBox.ipa" // 무브박스 옆에 두는 앱 파일

	renewEarly = 3 * 24 * time.Hour // 이만큼 남았을 때부터 연장한다
	warnEarly  = 2 * 24 * time.Hour // 이만큼 남았는데도 못 했으면 알린다
	warnGap    = 12 * time.Hour
	warnLate   = 3 * 24 * time.Hour // 기한이 지나고 이만큼 더 지나면 쓰지 않는 아이폰으로 보고 그만 알린다
)

// signPause 는 허가를 살피는 사이다. 시험할 때만 바꾼다.
var signPause = 20 * time.Second

// SignSettings 는 앱의 사용 허가에 대해 기억할 것들이다. 로그인한 표는 여기가 아니라 Windows 의 자격 증명에 있다.
type SignSettings struct {
	On      bool                 `json:"on"`      // 로그인해 두고 알아서 연장한다
	Account string               `json:"account"` // 화면에 보일 계정(가린 것)
	Phones  map[string]signedApp `json:"phones"`  // 아이폰마다
}

type signedApp struct {
	App     string `json:"app"`     // 앱의 번호. 앱이 없으면 빈 글
	Until   int64  `json:"until"`   // 열리는 기한(초)
	Name    string `json:"name"`    // 아이폰의 이름
	Version string `json:"version"` // 앱의 판
	Cert    string `json:"cert"`    // 앱을 서명했을 수 있는 인증서들의 표
	Warned  int64  `json:"warned"`
}

func (x signedApp) left() time.Duration { return time.Until(time.Unix(x.Until, 0)) }

// team 은 앱을 넣은 계정의 팀 번호다. 무료 계정으로 넣으면 앱의 번호 끝에 붙는다.
func (x signedApp) team() string {
	if t := strings.TrimPrefix(strings.TrimPrefix(x.App, appHead), "."); len(t) == 10 {
		return t
	}
	return ""
}

// signInfo 는 화면에 보일 모습이다.
type signInfo struct {
	Can     bool       `json:"can"` // 이 판에 도우미가 들어 있는지
	On      bool       `json:"on"`
	Account string     `json:"account"`
	Phone   string     `json:"phone"`
	Known   bool       `json:"known"` // 아이폰을 살펴본 적이 있는지
	Has     bool       `json:"has"`   // 아이폰에 앱이 있는지
	Wired   bool       `json:"wired"` // 지금 케이블로 꽂혀 있는지
	Until   int64      `json:"until"`
	Fresh   string     `json:"fresh"` // 이 폴더의 앱이 더 새 판이면 그 판
	File    bool       `json:"file"`  // 이 폴더에 앱 파일이 있는지
	Busy    string     `json:"busy"`  // 지금 하는 일: asking, putting, installing
	Done    float64    `json:"done"`  // 앱을 넣는 중이면 0~1
	Problem string     `json:"problem"`
	Code    int64      `json:"code"`
	Login   *signLogin `json:"login"` // 로그인하는 중이면
}

type signLogin struct {
	Step  string `json:"step"`  // wait, code. 끝났으면 빈 글이고 problem 에 까닭이 있다
	Asked int    `json:"asked"` // 몇 번째로 묻는 것인지
	signer.Question
	Problem string `json:"problem"`
	Code    int64  `json:"code"`
}

// signTry 는 아이폰 하나에 대해 해 본 일들이다.
type signTry struct {
	next   time.Time     // 실패한 뒤 다시 해 볼 때
	gap    time.Duration // 그 사이. 거듭 실패하면 길어진다
	looked time.Time     // 케이블로 꽂힌 것을 마지막으로 살펴본 때
	called time.Time     // 앱이 다녀간 지 오래된 자리로 마지막으로 불러 본 때
	bad    string        // 이 판을 넣지 못했다
	fails  int           // 그 판을 넣지 못한 횟수
	rest   time.Time     // 그 판을 스스로 다시 넣어 볼 때
	wire   bool          // 허가만으로는 되지 않아 케이블로 앱을 다시 넣어야 한다
	permit []byte        // 받아 놓고 아직 아이폰에 넣지 못한 허가
	got    time.Time
}

type signJob struct {
	mu      sync.Mutex
	help    *signer.Helper
	busy    bool
	step    string
	done    float64
	problem string
	code    int64
	login   *signLogin
	stop    context.CancelFunc // 로그인을 그만둔다
	answer  chan signer.Answer
	tries   map[string]*signTry
	file    ipa
}

func (j *signJob) set(f func(j *signJob)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	f(j)
}

// try 는 이 아이폰의 것이다. mu 를 쥔 채 부른다.
func (j *signJob) try(id string) *signTry {
	t := j.tries[id]
	if t == nil {
		t = &signTry{}
		if j.tries == nil {
			j.tries = map[string]*signTry{}
		}
		j.tries[id] = t
	}
	return t
}

// may 는 이 판을 스스로 넣어 봐도 되는지 본다. 세 번 넣지 못하면 사용자가 누를 때까지 하지 않는다.
func (t signTry) may(version string) bool {
	return t.bad != version || t.fails < 3 && time.Now().After(t.rest)
}

func (t *signTry) failed(version, kind string) {
	if t.bad != version {
		t.bad, t.fails = version, 0
	}
	if t.fails++; signStuck[kind] {
		t.fails = 3
	}
	t.rest = time.Now().Add(time.Duration(t.fails) * 30 * time.Minute)
}

// ---------------------------------------------------------------- 앱 파일

// ipa 는 무브박스 옆에 둔 앱 파일이다.
type ipa struct {
	Path, Version string // 2026.12.31.28. 읽지 못했으면 빈 글
	size          int64
	at            time.Time
}

func readIPA(name string) (string, error) {
	z, err := zip.OpenReader(name)
	if err != nil {
		return "", err
	}
	defer z.Close()
	for _, f := range z.File {
		if ok, _ := filepath.Match("Payload/*.app/Info.plist", f.Name); !ok && !(strings.HasPrefix(f.Name, "Payload/") && strings.HasSuffix(f.Name, ".app/Info.plist") && strings.Count(f.Name, "/") == 2) {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return "", err
		}
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(r, 4<<20))
		if err != nil {
			return "", err
		}
		var v struct{ CFBundleIdentifier, CFBundleShortVersionString, CFBundleVersion string }
		if _, err = plist.Unmarshal(b, &v); err != nil {
			return "", err
		}
		if v.CFBundleIdentifier != appHead {
			return "", errors.New("무브박스 앱이 아님: " + v.CFBundleIdentifier)
		}
		return v.CFBundleShortVersionString + "." + v.CFBundleVersion, nil
	}
	return "", errors.New("앱이 들어 있지 않음")
}

// ipa 는 지금 있는 앱 파일이다. 없으면 빈 값이다.
func (a *App) ipa() ipa {
	name := filepath.Join(a.dir, appFile)
	st, err := os.Stat(name)
	if err != nil {
		return ipa{}
	}
	a.sign.mu.Lock()
	defer a.sign.mu.Unlock()
	if old := a.sign.file; old.Path == name && old.size == st.Size() && old.at.Equal(st.ModTime()) {
		return old
	}
	v, err := readIPA(name)
	if err != nil {
		a.log.Printf("앱 파일을 읽지 못함: %v", err)
	}
	a.sign.file = ipa{Path: name, Version: v, size: st.Size(), at: st.ModTime()}
	return a.sign.file
}

// compare 는 '2026.12.31.28' 같은 판을 견준다. 앞의 것이 새것이면 양수다.
func compare(x, y string) int {
	a, b := strings.Split(x, "."), strings.Split(y, ".")
	for i := range max(len(a), len(b)) {
		n := func(s []string) int {
			if i >= len(s) {
				return 0
			}
			v, _ := strconv.Atoi(s[i])
			return v
		}
		if d := cmp.Compare(n(a), n(b)); d != 0 {
			return d
		}
	}
	return 0
}

func (f ipa) newer(than string) bool {
	return f.Version != "" && than != "" && compare(f.Version, than) > 0
}

// ---------------------------------------------------------------- 살피기

// certsOf 는 허가에 든 인증서들의 표다. 아이폰이 기한이 지난 허가를 치워 버린 뒤에도 앱을 무엇으로 서명했는지 알 수 있게 적어 둔다.
func certsOf(p apple.Permit) string {
	var all []string
	for _, c := range p.Certs {
		s := sha256.Sum256(c)
		all = append(all, hex.EncodeToString(s[:6]))
	}
	return strings.Join(all, " ")
}

// common 은 두 표에 함께 있는 인증서들이다. 앱이 그대로인 동안 앱을 연 허가마다 그 앱의 인증서가 들어 있었으므로, 겹치는 것만 남기면 무엇으로 서명했는지 좁혀진다.
func common(x, y string) string {
	all := strings.Fields(y)
	return strings.Join(slices.DeleteFunc(strings.Fields(x), func(c string) bool { return !slices.Contains(all, c) }), " ")
}

// signLook 은 아이폰에 든 앱과 그 기한을 살펴 적어 둔다.
func (a *App) signLook(p *apple.Phone) (x signedApp, err error) {
	apps, err := p.AppsLike(appHead)
	if err != nil {
		return x, err
	}
	permits, err := p.Permits()
	if err != nil {
		return x, err
	}
	x.Name = p.Name
	var best apple.Permit
	for _, one := range apps {
		if one.ID != appHead && !strings.HasPrefix(one.ID, appHead+".") {
			continue
		}
		var b apple.Permit
		for _, q := range permits {
			if q.App == one.ID && q.Covers(p.Device.UDID) && q.Until.After(b.Until) {
				b = q
			}
		}
		if x.App == "" || b.Until.After(best.Until) {
			x.App, x.Version, best = one.ID, one.Version+"."+one.Build, b
		}
	}
	id := p.Device.UDID
	a.mu.Lock()
	s := &a.st.Settings.Sign
	if s.Phones == nil {
		s.Phones = map[string]signedApp{}
	}
	old, known := s.Phones[id]
	if x.Warned = old.Warned; !best.Until.IsZero() {
		x.Until, x.Cert = best.Until.Unix(), certsOf(best)
		if both := common(old.Cert, x.Cert); both != "" && x.App == old.App && x.Version == old.Version {
			x.Cert = both
		}
	} else if x.App != "" && x.App == old.App { // 기한이 지난 허가를 아이폰이 치웠다
		x.Until, x.Cert = min(old.Until, time.Now().Unix()), old.Cert
	}
	changed := !known || old != x
	if changed {
		s.Phones[id] = x
		_ = a.st.Settings.save(a.home)
	}
	a.mu.Unlock()
	a.sign.set(func(j *signJob) {
		t := j.try(id)
		if t.looked = time.Now(); known && x.Until > old.Until+86400 && !j.busy { // 다른 프로그램으로 앱을 다시 넣었다
			if *t = (signTry{looked: t.looked, called: t.called}); j.problem != "login" {
				j.problem = ""
			}
		}
	})
	switch {
	case changed && x.App == "":
		a.log.Printf("아이폰 앱: %s 에 무브박스 앱이 없음", x.Name)
	case changed:
		a.log.Printf("아이폰 앱: %s · %s 판 · %s 까지 열림", x.Name, x.Version, time.Unix(x.Until, 0).Format(time.DateTime))
	}
	return x, nil
}

// signNear 는 이 아이폰에 닿는 길을 찾는다. 케이블이 먼저고, 없으면 앱이 말을 걸어 온 같은 Wi-Fi 의 자리로 부른다.
func (a *App) signNear(id string, wired []apple.Device, now bool) (*apple.Phone, error) {
	if i := slices.IndexFunc(wired, func(d apple.Device) bool { return d.UDID == id }); i >= 0 {
		return apple.Open(wired[i])
	}
	a.mu.Lock()
	s := a.cloud
	a.mu.Unlock()
	if s == nil {
		return nil, nil
	}
	for _, k := range s.Keys() {
		if k.Near == "" || k.Phone != "" && k.Phone != id {
			continue
		}
		if age := time.Since(time.Unix(k.Seen, 0)); !now && (k.Way != "lan" || age > 3*time.Minute) { // 앱을 닫은 지 한참 되었다. 아이폰이 그 자리에 있을 수도 있으니 이따금 불러 본다
			call := false
			a.sign.set(func(j *signJob) {
				if t := j.try(id); age < 48*time.Hour && time.Since(t.called) > 10*time.Minute {
					t.called, call = time.Now(), true
				}
			})
			if !call {
				continue
			}
		}
		if p, err := apple.Open(apple.Device{UDID: id, Address: k.Near}); err == nil {
			return p, nil
		}
	}
	return nil, nil
}

// appInUse 는 이 아이폰의 앱이 방금까지 말을 걸어 왔는지 본다. 쓰고 있는 앱을 새 판으로 바꾸면 갑자기 닫힌다.
func (a *App) appInUse(id string) bool {
	a.mu.Lock()
	s := a.cloud
	a.mu.Unlock()
	return s != nil && slices.ContainsFunc(s.Keys(), func(k cloud.Key) bool {
		return (k.Phone == "" || k.Phone == id) && time.Since(time.Unix(k.Seen, 0)) < 2*time.Minute
	})
}

func (a *App) backingUp() bool {
	a.saving.mu.Lock()
	defer a.saving.mu.Unlock()
	return a.saving.cancel != nil
}

// Signed 는 앱에 알려 줄 기한이다.
func (h cloudHost) Signed(phone string) *cloud.Signed {
	h.a.mu.Lock()
	defer h.a.mu.Unlock()
	if x := h.a.st.Settings.Sign.Phones[phone]; x.App != "" && x.Until > 0 {
		return &cloud.Signed{App: x.App, Until: x.Until, Auto: h.a.st.Settings.Sign.On}
	}
	return nil
}

// signShown 은 화면에 보일 모습이다. a.mu 를 쥐지 않은 채 부른다.
func (a *App) signShown() signInfo {
	file := a.ipa()
	a.mu.Lock()
	s := a.st.Settings.Sign
	out := signInfo{On: s.On, Account: s.Account, File: file.Version != ""}
	var shown signedApp
	best := -1
	for id, x := range s.Phones { // 앱이 있고 꽂혀 있는 것, 앱이 있는 것, 꽂혀 있는 것 순서. 같으면 기한이 가까운 것
		here, rank := slices.ContainsFunc(a.st.Phones, func(p plugged) bool { return p.ID == id }), 0
		if x.App != "" {
			rank += 2
		}
		if here {
			rank++
		}
		if rank > best || rank == best && x.Until < shown.Until {
			best, shown, out.Known, out.Wired = rank, x, true, here
		}
	}
	a.mu.Unlock()
	out.Phone, out.Has, out.Until = shown.Name, shown.App != "", shown.Until
	if file.newer(shown.Version) {
		out.Fresh = file.Version
	}
	a.sign.set(func(j *signJob) {
		out.Can, out.Busy, out.Done, out.Problem, out.Code = j.help.Ready(), j.step, j.done, j.problem, j.code
		if j.login != nil {
			l := *j.login
			out.Login = &l
		}
	})
	return out
}

// ---------------------------------------------------------------- 연장하기

// 다시 해 볼 때가 까닭마다 다르다. signStuck 은 사용자가 무언가 해야 풀리는 것, signAway 는 아이폰에 닿기만 하면 되는 것이다. 그 밖의 것은 사이를 늘려 가며 다시 해 본다.
var (
	signStuck = map[string]bool{"login": true, "team": true, "banned": true, "certs": true, "ipa": true, "locked": true}
	signAway  = map[string]bool{"unlock": true, "lost": true, "trust": true, "cable": true, "wire": true, "busy": true}
)

// signTick 은 연장할 아이폰이 있는지 보고, 닿을 수 있으면 연장한다.
func (a *App) signTick() {
	a.mu.Lock()
	on, busy := a.st.Settings.Sign.On, a.busy
	phones := maps.Clone(a.st.Settings.Sign.Phones)
	a.mu.Unlock()
	if busy {
		return
	}
	wired, _ := apple.Devices()
	for _, d := range wired { // 앱을 손으로 다시 넣었거나 지웠을 수 있다
		var at time.Time
		a.sign.set(func(j *signJob) { at = j.try(d.UDID).looked })
		if time.Since(at) < 10*time.Minute {
			continue
		}
		if p, err := apple.Open(d); err == nil {
			if x, err := a.signLook(p); err == nil {
				if phones == nil {
					phones = map[string]signedApp{}
				}
				phones[d.UDID] = x
			}
		}
	}
	file := a.ipa()
	for _, id := range slices.SortedFunc(maps.Keys(phones), func(x, y string) int { return cmp.Compare(phones[x].Until, phones[y].Until) }) {
		x := phones[id]
		if x.App == "" {
			continue
		}
		if !on {
			a.signWarn(id, x, false)
			continue
		}
		var try signTry
		var running bool
		a.sign.set(func(j *signJob) { try, running = *j.try(id), j.busy })
		if running {
			return
		}
		cabled := slices.ContainsFunc(wired, func(d apple.Device) bool { return d.UDID == id })
		fresh := cabled && file.newer(x.Version) && try.may(file.Version) && !a.appInUse(id) && !a.backingUp()
		if x.left() > renewEarly && !fresh {
			continue
		}
		if time.Now().After(try.next) && (cabled || !try.wire) {
			if p, _ := a.signNear(id, wired, false); p != nil {
				if a.signTake() {
					a.signRun(p, false, false)
				}
				return
			}
		}
		a.signWarn(id, x, true)
	}
}

// signWarn 은 기한이 이틀도 남지 않았는데 연장하지 못하고 있으면 알린다. 밤에는 급할 때만 알린다.
func (a *App) signWarn(id string, x signedApp, on bool) {
	now := time.Now()
	night := now.Hour() < 8 || now.Hour() >= 22
	if left := x.left(); left > warnEarly || left < -warnLate || now.Sub(time.Unix(x.Warned, 0)) < warnGap || night && left > 12*time.Hour || !on && now.Sub(time.Unix(x.Warned, 0)) < 2*warnGap {
		return
	}
	a.mu.Lock()
	x = a.st.Settings.Sign.Phones[id]
	x.Warned = now.Unix()
	a.st.Settings.Sign.Phones[id] = x
	_ = a.st.Settings.save(a.home)
	a.mu.Unlock()
	head, text := "signSoon", "signSoonText"
	if x.left() < 0 {
		head = "signOver"
	}
	if !on {
		text = "signSoonOff"
	}
	a.log.Printf("아이폰 앱: 기한이 다가온다고 알림 · %s · %s 남음 · 자동 연장 %v", x.Name, x.left().Round(time.Hour), on)
	a.tell(head, text)
}

func (a *App) tell(head, text string) {
	if a.desk != nil && !a.desk.Tell(a.Say(head), a.Say(text)) {
		a.log.Printf("알림을 띄우지 못함: %s", a.Say(head))
	}
}

// signNow 는 사용자가 누른 대로 지금 바로 연장한다. replace 면 서명 인증서 자리가 없을 때 옛것을 버린다.
func (a *App) signNow(replace bool) {
	wired, err := apple.Devices()
	a.mu.Lock()
	phones := maps.Clone(a.st.Settings.Sign.Phones)
	a.mu.Unlock()
	ids := slices.SortedFunc(maps.Keys(phones), func(x, y string) int { return cmp.Compare(phones[x].Until, phones[y].Until) })
	ids = slices.DeleteFunc(ids, func(id string) bool { return phones[id].App == "" })
	plugged := func(id string) bool {
		return slices.ContainsFunc(wired, func(d apple.Device) bool { return d.UDID == id })
	}
	slices.SortStableFunc(ids, func(x, y string) int { // 케이블로 꽂힌 것부터
		switch {
		case plugged(x) == plugged(y):
			return 0
		case plugged(x):
			return -1
		}
		return 1
	})
	for _, d := range wired { // 앱이 아직 없는 아이폰
		if !slices.Contains(ids, d.UDID) {
			ids = append(ids, d.UDID)
		}
	}
	for _, id := range ids {
		p, e := a.signNear(id, wired, true)
		if p != nil {
			if a.signTake() {
				go a.signRun(p, true, replace)
			}
			return
		}
		if e != nil {
			err = e
		}
	}
	kind := "cable"
	if len(wired) > 0 && err != nil {
		kind = signKind(err)
	}
	a.log.Printf("아이폰 앱: 지금 연장할 아이폰에 닿지 못함 · 케이블로 꽂힌 것 %d대 · %v", len(wired), err)
	a.sign.set(func(j *signJob) { j.problem, j.code = kind, 0 })
	a.cloudLook()
}

// signKind 는 까닭의 갈래다. 도우미가 말한 것이 아니면 아이폰과의 연결에서 난 것이다.
func signKind(err error) string {
	var f *signer.Fail
	if errors.As(err, &f) {
		return f.Kind
	}
	switch apple.CodeOf(err) {
	case apple.Locked:
		return "unlock"
	case apple.Unplugged, apple.NoService:
		return "lost"
	case apple.NotPaired:
		return "trust"
	case apple.Refused, apple.Broken:
		return "phone"
	}
	return "other"
}

// signTake 는 연장하는 일을 맡는다. 이미 하는 중이면 맡지 못한다.
func (a *App) signTake() (taken bool) {
	a.sign.set(func(j *signJob) {
		if taken = !j.busy; taken {
			j.busy, j.step, j.done = true, "asking", 0
		}
	})
	a.cloudLook()
	return taken
}

// signRun 은 아이폰 하나의 앱을 연장하고, 되지 않으면 까닭과 다시 해 볼 때를 적는다.
func (a *App) signRun(p *apple.Phone, force, replace bool) {
	began, id, how := time.Now(), p.Device.UDID, "케이블"
	if p.Device.Address != "" {
		how = "Wi-Fi"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	did, late, err := a.signPut(ctx, p, force, replace)
	kind, code := "", int64(0)
	if err != nil {
		var f *signer.Fail
		if kind = signKind(err); errors.As(err, &f) {
			code = f.Code
		}
		a.log.Printf("아이폰 앱: 연장하지 못함 · %s · %s %d · %.0f초 · %v", how, kind, code, time.Since(began).Seconds(), err)
	} else if did != "" {
		a.mu.Lock()
		x := a.st.Settings.Sign.Phones[id]
		a.mu.Unlock()
		a.log.Printf("아이폰 앱: %s · %s · %s 까지 열림 · %.0f초", did, how, time.Unix(x.Until, 0).Format(time.DateTime), time.Since(began).Seconds())
	}
	told := false
	a.sign.set(func(j *signJob) {
		t, was := j.try(id), j.problem
		j.busy, j.step, j.done, j.problem, j.code = false, "", 0, kind, code
		switch {
		case kind == "":
			*t = signTry{looked: t.looked, called: t.called, bad: t.bad, fails: t.fails, rest: t.rest}
			if late != nil { // 연장은 했지만 새 판을 넣지 못했다
				j.problem = signKind(late)
			}
		case signStuck[kind]:
			t.next = time.Now().Add(1000 * time.Hour)
			told = kind != was && !force
		case signAway[kind]:
			t.next = time.Now().Add(2 * time.Minute)
			if t.wire = t.wire || kind == "wire"; !force && kind != "wire" { // 아직 때가 남았다. 다음에 닿으면 한다
				j.problem = ""
			}
		default:
			if t.gap = min(max(t.gap*2, 30*time.Minute), 6*time.Hour); kind == "apps" {
				t.gap = 12 * time.Hour
			}
			t.next = time.Now().Add(t.gap)
		}
	})
	a.cloudLook()
	if told {
		a.tell("signStuck", "signStuckText")
	}
}

func failed(kind, text string) error { return &signer.Fail{Kind: kind, Text: text} }

// signPut 은 새 허가를 받아 넣는다. 그것으로 되지 않으면 케이블로 앱을 다시 넣는다.
// did 는 한 일이다. late 는 연장과 따로, 새 판을 넣지 못한 까닭이다.
func (a *App) signPut(ctx context.Context, p *apple.Phone, force, replace bool) (did string, late, err error) {
	x, err := a.signLook(p)
	if err != nil {
		return "", nil, err
	}
	file, wired, id := a.ipa(), p.Device.Address == "", p.Device.UDID
	if wired {
		if e := p.AllowAir(); e != nil { // 다음에는 Wi-Fi 로도 연장할 수 있게
			a.log.Printf("아이폰 앱: Wi-Fi 연결을 켜지 못함: %v", e)
		}
	}
	if x.App == "" {
		switch {
		case !force:
			return "", nil, nil
		case !wired:
			return "", nil, failed("cable", "아이폰에 앱이 없음")
		}
		return "앱을 넣음", nil, a.signInstall(ctx, p, x, file, replace)
	}
	may := force
	a.sign.set(func(j *signJob) { may = may || j.try(id).may(file.Version) })
	if replace || wired && file.newer(x.Version) && may {
		if err = a.signInstall(ctx, p, x, file, replace); err == nil {
			return "앱을 다시 넣음(" + file.Version + ")", nil, nil
		}
		switch kind := signKind(err); {
		case replace, signAway[kind], kind == "net", kind == "login", kind == "stop", kind == "banned":
			return "", nil, err // 허가를 받는 것도 마찬가지다
		}
		a.log.Printf("아이폰 앱: 새 판을 넣지 못함. 허가만 연장해 봄: %v", err)
		a.sign.set(func(j *signJob) { j.try(id).failed(file.Version, signKind(err)); j.step, j.done = "asking", 0 })
		a.cloudLook()
		late = err
	}
	if !force && x.left() > renewEarly {
		return "", late, nil
	}
	raw, err := a.signFetch(ctx, x.App, id, p.Name)
	if err != nil {
		return "", late, err
	}
	fresh, err := apple.ParsePermit(raw)
	if err != nil {
		return "", late, err
	}
	why, both := "", common(x.Cert, certsOf(fresh))
	again := wired && late == nil && file.Version != "" && compare(file.Version, x.Version) >= 0 // 앱을 다시 넣을 수 있다
	switch {
	case fresh.App != x.App:
		why = "다른 앱의 허가 " + fresh.App
	case !fresh.Covers(id):
		why = "이 아이폰이 들어 있지 않음"
	case x.Cert != "" && both == "":
		why = "앱을 서명한 인증서가 새 허가에 없음"
	case (x.Cert == "" || both != x.Cert) && again:
		why = "앱을 서명한 인증서가 새 허가에 있는지 확실하지 않음"
	case fresh.Until.Unix() < x.Until+600 && x.left() < renewEarly: // Apple 이 이따금 전과 같은 기한을 준다
		a.sign.set(func(j *signJob) { j.try(id).permit = nil })
		return "", late, failed("same", "새 허가의 기한이 늘지 않음 "+fresh.Until.Local().Format(time.DateTime))
	}
	if why == "" {
		a.sign.set(func(j *signJob) { j.step = "putting" })
		a.cloudLook()
		err = p.PutPermit(raw)
		switch {
		case err == nil:
			if x, err = a.signLook(p); err != nil {
				return "", late, err
			}
			if x.Until >= fresh.Until.Unix() {
				a.signTidy(p, x.App)
				return "사용 허가를 연장함", late, nil
			}
			why = "넣었는데 아이폰에 보이지 않음"
		case signBlocked(err):
			return "", late, failed("banned", err.Error())
		case apple.CodeOf(err) != apple.Refused:
			return "", late, err
		default:
			why = err.Error()
		}
	}
	switch {
	case late != nil: // 다시 넣는 것은 방금 해 보았다
		return "", nil, late
	case !wired:
		return "", nil, failed("wire", "허가만으로는 되지 않음: "+why)
	case a.backingUp():
		return "", nil, failed("busy", "전체 백업 중")
	}
	a.log.Printf("아이폰 앱: 허가만으로는 되지 않아 앱을 다시 넣음: %s", why)
	return "앱을 다시 넣음(" + file.Version + ")", nil, a.signInstall(ctx, p, x, file, replace)
}

// signFetch 는 새 허가를 받는다. 받아 놓고 아이폰에 넣지 못한 것이 있으면 그것을 쓴다. 아이폰이 오락가락할 때 Apple 에 거듭 묻지 않게 한다.
func (a *App) signFetch(ctx context.Context, app, id, name string) (raw []byte, err error) {
	a.sign.set(func(j *signJob) {
		if t := j.try(id); time.Since(t.got) < 6*time.Hour {
			raw = t.permit
		}
	})
	if p, e := apple.ParsePermit(raw); e == nil && p.App == app {
		return raw, nil
	}
	if raw, err = a.sign.help.Renew(ctx, app, appName, id, name); err == nil {
		a.sign.set(func(j *signJob) { t := j.try(id); t.permit, t.got = raw, time.Now() })
	}
	return raw, err
}

// signTidy 는 기한이 지난 이 앱의 허가들을 아이폰에서 치운다. 연장할 때마다 하나씩 쌓이기 때문이다. 아직 쓸 수 있는 것은 두어 건드리지 않는다.
func (a *App) signTidy(p *apple.Phone, app string) {
	all, err := p.Permits()
	if err != nil {
		return
	}
	for _, x := range all {
		if x.App == app && time.Since(x.Until) > time.Hour {
			if err = p.DropPermit(x.ID); err != nil {
				a.log.Printf("아이폰 앱: 지난 허가를 치우지 못함: %v", err)
				return
			}
		}
	}
}

// signBlocked 는 애플이 이 계정의 앱을 막았다는 iOS 의 말인지 본다.
func signBlocked(err error) bool {
	s := err.Error()
	return strings.Contains(s, "0xe8008024") || strings.Contains(s, "0xe8008018")
}

func (a *App) signInstall(ctx context.Context, p *apple.Phone, x signedApp, file ipa, replace bool) error {
	switch {
	case file.Version == "":
		return failed("ipa", "무브박스 옆에 "+appFile+" 가 없음")
	case x.Version != "" && compare(file.Version, x.Version) < 0:
		return failed("ipa", "아이폰의 앱("+x.Version+")이 "+appFile+"("+file.Version+")보다 새것")
	}
	a.sign.set(func(j *signJob) { j.step, j.done = "installing", 0 })
	a.cloudLook()
	if err := a.sign.help.Install(ctx, file.Path, p.Device.UDID, p.Name, x.team(), replace, func(done float64) {
		a.sign.set(func(j *signJob) { j.done = done })
		a.set(func(s *state) { s.Cloud.Sign.Done = done })
	}); err != nil {
		return err
	}
	now, err := a.signLook(p)
	if err != nil {
		return err
	}
	if now.App == "" || compare(now.Version, file.Version) != 0 || now.left() < 24*time.Hour {
		return failed("phone", "넣었는데 아이폰에 보이지 않음: "+now.App+" "+now.Version)
	}
	return nil
}

func (a *App) watchSigned() {
	if !a.sign.help.Ready() {
		return
	}
	a.mu.Lock()
	on := a.st.Settings.Sign.On
	a.mu.Unlock()
	if on {
		if a.desk != nil {
			a.desk.Tray(true) // 창을 닫아도 켜져 있다
		}
		if acc, err := a.sign.help.Status(context.Background()); err != nil || acc.Email == "" { // 자격 증명을 지웠거나 폴더째 다른 PC 로 옮겨 왔을 수 있다
			a.log.Printf("아이폰 앱: 해 둔 로그인이 없음: %v", err)
			a.sign.set(func(j *signJob) { j.problem = "login" })
		} else {
			a.log.Printf("아이폰 앱: 자동 연장 켜져 있음 · 로그인 기한 %s", time.UnixMilli(acc.Until).Format(time.DateTime))
		}
	}
	for a.sleep(signPause) {
		a.signTick()
	}
}

// ---------------------------------------------------------------- 로그인

// signIn 은 Apple 계정으로 로그인한다. 암호는 도우미에게 넘기기만 하고 어디에도 적지 않는다.
func (a *App) signIn(email, password string) error {
	if email = strings.TrimSpace(email); email == "" || password == "" {
		return errors.New("계정이나 암호가 비어 있음")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	answer, taken := make(chan signer.Answer, 1), false
	a.sign.set(func(j *signJob) {
		if taken = j.stop == nil; taken {
			j.stop, j.answer, j.login = cancel, answer, &signLogin{Step: "wait"}
		}
	})
	if !taken {
		cancel()
		return errBusy
	}
	a.mu.Lock()
	team, last := "", int64(0)
	for _, x := range a.st.Settings.Sign.Phones {
		if x.team() != "" && x.Until > last {
			team, last = x.team(), x.Until
		}
	}
	a.mu.Unlock()
	a.cloudLook()
	go func() {
		defer cancel()
		began, asked := time.Now(), 0
		acc, err := a.sign.help.Login(ctx, email, password, team, func(q signer.Question) signer.Answer {
			a.log.Printf("아이폰 앱: Apple 이 확인 번호를 물음 · 문자 %v · 고르기 %v · 전화번호 %d개 · 앞의 번호가 틀림 %v", q.SMS, q.Choose, len(q.Numbers), q.Wrong != "")
			asked++
			a.sign.set(func(j *signJob) { j.login = &signLogin{Step: "code", Asked: asked, Question: q} })
			a.cloudLook()
			select {
			case r := <-answer:
				a.sign.set(func(j *signJob) { j.login = &signLogin{Step: "wait"} })
				a.cloudLook()
				return r
			case <-ctx.Done():
				return signer.Answer{}
			}
		})
		if err == nil {
			a.mu.Lock()
			s := &a.st.Settings.Sign
			s.On, s.Account = true, acc.Email
			err = a.st.Settings.save(a.home)
			a.mu.Unlock()
			a.log.Printf("아이폰 앱: 로그인함 · %.0f초 · 로그인 기한 %s", time.Since(began).Seconds(), time.UnixMilli(acc.Until).Format(time.DateTime))
		} else {
			a.log.Printf("아이폰 앱: 로그인하지 못함 · %.0f초 · %v", time.Since(began).Seconds(), err)
		}
		if err == nil {
			a.sign.set(func(j *signJob) { j.problem, j.code = "", 0; clear(j.tries) })
			if a.desk != nil {
				a.desk.Tray(true)
			}
			a.signNow(false) // 정말 되는지 바로 해 본다
		}
		a.sign.set(func(j *signJob) {
			var f *signer.Fail
			if j.stop, j.answer, j.login = nil, nil, nil; err != nil && signer.KindOf(err) != "stop" {
				j.login = &signLogin{Problem: signer.KindOf(err)}
				if errors.As(err, &f) {
					j.login.Code = f.Code
				}
			}
		})
		a.cloudLook()
	}()
	return nil
}

func (a *App) signAnswer(r signer.Answer) error {
	var to chan signer.Answer
	a.sign.set(func(j *signJob) {
		if j.login != nil && j.login.Step == "code" {
			to = j.answer
		}
	})
	if to == nil {
		return errors.New("묻고 있지 않음")
	}
	select {
	case to <- r:
	default:
	}
	return nil
}

// signLeave 는 로그인을 그만두거나, 로그인하지 못했다는 말을 치운다.
func (a *App) signLeave() {
	a.sign.set(func(j *signJob) {
		if j.stop != nil {
			j.stop()
		} else {
			j.login = nil
		}
	})
}

// signOut 은 로그인을 지우고 자동 연장을 그만둔다.
func (a *App) signOut() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := a.sign.help.Logout(ctx); err != nil {
		return err
	}
	a.mu.Lock()
	s := &a.st.Settings.Sign
	s.On, s.Account = false, ""
	err, alone := a.st.Settings.save(a.home), a.cloud == nil
	a.mu.Unlock()
	a.sign.set(func(j *signJob) { j.problem, j.code, j.login = "", 0, nil; clear(j.tries) })
	a.log.Printf("아이폰 앱: 로그인을 지움")
	if alone && a.desk != nil {
		a.desk.Tray(false)
	}
	return err
}
