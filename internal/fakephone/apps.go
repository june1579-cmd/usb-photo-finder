package fakephone

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"howett.net/plist"
)

// 앱과 사용 허가의 아이폰 쪽.

// Program 은 가짜 아이폰에 설치된 앱 하나다.
type Program struct{ Version, Build string }

var serial atomic.Int64

// MakePermit 은 시험용 사용 허가를 만든다. 진짜처럼 봉투 안에 plist 가 들어 있다.
func MakePermit(app, team, udid string, until time.Time, certs ...string) []byte {
	list := [][]byte{}
	for _, c := range certs {
		list = append(list, []byte(c))
	}
	body, err := plist.MarshalIndent(map[string]any{
		"AppIDName": "MoveBox", "Name": "iOS Team Provisioning Profile: " + app, "UUID": fmt.Sprintf("%08X-0000-4000-8000-%012X", until.Unix()&0xFFFFFFFF, serial.Add(1)), "TeamIdentifier": []string{team}, "TeamName": "시험",
		"ApplicationIdentifierPrefix": []string{team}, "CreationDate": until.AddDate(0, 0, -7).UTC().Truncate(time.Second), "ExpirationDate": until.UTC().Truncate(time.Second), "TimeToLive": 7, "Version": 1,
		"LocalProvision": true, "ProvisionedDevices": []string{udid}, "DeveloperCertificates": list,
		"Entitlements": map[string]any{"application-identifier": team + "." + app, "com.apple.developer.team-identifier": team, "get-task-allow": true, "keychain-access-groups": []string{team + ".*"}, "com.apple.security.application-groups": []string{"group." + app}},
	}, plist.XMLFormat, "\t")
	if err != nil {
		panic(err)
	}
	return append(append([]byte{0x30, 0x82, 0x2f, 0x1a, 0x06, 0x09, 0x2a, 0x86, 0x48}, body...), 0xa0, 0x82, 0x0d, 0x3f)
}

func permitted(raw []byte) (id, app string, until time.Time, ok bool) {
	s := string(raw)
	from, to := strings.Index(s, "<?xml"), strings.LastIndex(s, "</plist>")
	if from < 0 || to < 0 {
		return
	}
	var v struct {
		UUID           string
		ExpirationDate time.Time
		Entitlements   map[string]any
	}
	if _, err := plist.Unmarshal([]byte(s[from:to+8]), &v); err != nil {
		return
	}
	full, _ := v.Entitlements["application-identifier"].(string)
	_, app, _ = strings.Cut(full, ".")
	return v.UUID, app, v.ExpirationDate, true
}

// AppID 는 무료 계정으로 넣은 무브박스 앱의 번호다.
const AppID = "app.movebox.personal." + SignerTeam

// Install 은 무브박스 앱이 들어 있는 것으로 한다. version 은 2026.12.31.27 처럼 적는다. 빈 글이면 앱이 없는 것으로 한다.
func (p *Phone) Install(version string, left time.Duration, cert string) {
	i := strings.LastIndex(version, ".")
	p.Set(func(p *Phone) {
		if p.Programs, p.Permits = map[string]Program{}, nil; i > 0 {
			p.Programs[AppID] = Program{version[:i], version[i+1:]}
			p.Permits = [][]byte{MakePermit(AppID, SignerTeam, UDID, time.Now().Add(left), strings.Fields(cert)...)}
		}
	})
}

// Has 는 들어 있는 무브박스 앱의 판이다. 없으면 빈 글이다.
func (p *Phone) Has() string {
	if x, ok := get(p, func(p *Phone) map[string]Program { return p.programs() })[AppID]; ok {
		return x.Version + "." + x.Build
	}
	return ""
}

// Door 는 시험하는 쪽에서 앱과 허가를 부리는 창구다. 앱을 바꾸거나(version, left, cert), 새 허가나 설치를 물리치게 한다(permit, install). 답은 지금 모습이다.
func (p *Phone) Door(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Has("version") {
		left, _ := time.ParseDuration(q.Get("left"))
		p.Install(q.Get("version"), left, cmp.Or(q.Get("cert"), "cert-1"))
		p.Set(func(p *Phone) {
			p.RefusePermit, _ = strconv.ParseInt(q.Get("permit"), 0, 64)
			p.RefuseInstall = q.Get("install")
		})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"version": p.Has(), "until": p.Opens(AppID).Unix()})
}

// Opens 는 이 앱이 지금 열리는 기한이다. 허가가 없으면 0 이다.
func (p *Phone) Opens(app string) (until time.Time) {
	for _, raw := range get(p, func(p *Phone) [][]byte { return slices.Clone(p.Permits) }) {
		if _, a, u, ok := permitted(raw); ok && a == app && u.After(until) {
			until = u
		}
	}
	return until
}

func (p *Phone) agent(c net.Conn) error {
	t := newTalk(c)
	for {
		var m struct {
			MessageType, ProfileType, ProfileID string
			Profile                             []byte
		}
		if err := t.hear(&m); err != nil {
			return err
		}
		r := map[string]any{"Status": int64(0)}
		switch {
		case m.ProfileType != "Provisioning":
			r["Status"] = int64(-402653179)
		case m.MessageType == "CopyAll":
			r["Payload"] = get(p, func(p *Phone) [][]byte { return append([][]byte{}, p.Permits...) })
		case m.MessageType == "Install":
			if no := get(p, func(p *Phone) int64 { return p.RefusePermit }); no != 0 {
				r["Status"] = no
				break
			}
			if _, _, _, ok := permitted(m.Profile); !ok {
				r["Status"] = int64(-402653172)
				break
			}
			p.Set(func(p *Phone) { p.Permits = append(p.Permits, m.Profile) })
		case m.MessageType == "Remove":
			p.Set(func(p *Phone) {
				n := len(p.Permits)
				if p.Permits = slices.DeleteFunc(p.Permits, func(raw []byte) bool { id, _, _, _ := permitted(raw); return id == m.ProfileID }); len(p.Permits) == n {
					r["Status"] = int64(-402653180)
				}
			})
		default:
			r["Status"] = int64(-402653180)
		}
		if err := t.say(r); err != nil {
			return err
		}
	}
}

func (p *Phone) installed(c net.Conn) error {
	t := newTalk(c)
	var m struct {
		Command, PackagePath string
		ClientOptions        map[string]any
	}
	if err := t.hear(&m); err != nil {
		return err
	}
	switch m.Command {
	case "Browse":
		if err := t.say(map[string]any{"Status": "BrowsingApplications", "CurrentList": []any{map[string]any{"CFBundleIdentifier": "com.kakao.talk", "ApplicationSINF": []byte("sinf"), "iTunesMetadata": []byte("meta")}}}); err != nil {
			return err
		}
		for id, v := range get(p, func(p *Phone) map[string]Program { return p.programs() }) {
			if err := t.say(map[string]any{"Status": "BrowsingApplications", "CurrentList": []any{map[string]any{"CFBundleIdentifier": id, "CFBundleShortVersionString": v.Version, "CFBundleVersion": v.Build}}}); err != nil {
				return err
			}
		}
	case "Install", "Upgrade":
		for _, n := range []int{5, 30, 60, 90} {
			if err := t.say(map[string]any{"Status": "CopyingApplication", "PercentComplete": n}); err != nil {
				return err
			}
			time.Sleep(40 * time.Millisecond)
		}
		if why := get(p, func(p *Phone) string { return p.RefuseInstall }); why != "" {
			return t.say(map[string]any{"Error": "ApplicationVerificationFailed", "ErrorDescription": why})
		}
		if err := p.take(filepath.Join(p.Root, filepath.FromSlash(m.PackagePath))); err != nil {
			return t.say(map[string]any{"Error": "InvalidPackage", "ErrorDescription": err.Error()})
		}
	default:
		return t.say(map[string]any{"Error": "APIInternalError"})
	}
	return t.say(map[string]any{"Status": "Complete"})
}

// programs 는 설치된 앱들이다. 정해 두지 않았으면 무브박스만 있다.
func (p *Phone) programs() map[string]Program {
	if p.Programs == nil {
		return map[string]Program{"app.movebox.phone": {Version: "1.0", Build: "1"}}
	}
	out := map[string]Program{}
	for k, v := range p.Programs {
		out[k] = v
	}
	return out
}

// take 는 올려 둔 앱을 설치한다.
func (p *Phone) take(dir string) error {
	defer os.RemoveAll(dir)
	raw, err := os.ReadFile(filepath.Join(dir, "Info.plist"))
	if err != nil {
		return err
	}
	var info struct{ CFBundleIdentifier, CFBundleShortVersionString, CFBundleVersion string }
	if _, err = plist.Unmarshal(raw, &info); err != nil {
		return err
	}
	permit, err := os.ReadFile(filepath.Join(dir, "embedded.mobileprovision"))
	if err != nil {
		return err
	}
	if _, app, until, ok := permitted(permit); !ok || app != info.CFBundleIdentifier || until.Before(time.Now()) {
		return fmt.Errorf("허가가 맞지 않음 %s %s", app, info.CFBundleIdentifier)
	}
	p.Set(func(p *Phone) {
		if p.Programs == nil {
			p.Programs = map[string]Program{}
		}
		p.Programs[info.CFBundleIdentifier] = Program{info.CFBundleShortVersionString, info.CFBundleVersion}
		p.Permits = append(p.Permits, permit)
	})
	return nil
}
