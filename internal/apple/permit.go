package apple

import (
	"bytes"
	"strings"
	"time"

	"howett.net/plist"
)

// App Store 를 거치지 않고 넣은 앱은 '사용 허가'(provisioning profile)가 있는 동안에만 열린다. 무료 Apple 계정이면 7일이다.
// 허가는 앱과 따로 넣을 수 있다. 같은 인증서로 서명한 앱이면, 새 허가만 넣어도 그 기한까지 열린다. 앱은 건드리지 않는다.

// Permit 은 사용 허가 하나다.
type Permit struct {
	ID          string
	App         string // 앱의 번호. 무료 계정으로 넣은 앱에는 끝에 팀 번호가 붙는다(app.movebox.personal.ABCDE12345)
	Team        string
	Made, Until time.Time
	Phones      []string // 이 허가로 앱을 열 수 있는 기기들
	Certs       [][]byte // 앱을 서명할 수 있는 인증서들
	Raw         []byte
}

// ParsePermit 은 허가를 읽는다. 허가는 Apple 이 서명한 봉투이고, 그 안에 plist 가 그대로 들어 있다. 서명은 아이폰이 확인한다.
func ParsePermit(raw []byte) (Permit, error) {
	from, to := bytes.Index(raw, []byte("<?xml")), bytes.LastIndex(raw, []byte("</plist>"))
	if from < 0 || to < from {
		return Permit{}, fail(Broken, nil, "사용 허가가 아님")
	}
	var v struct {
		UUID                         string
		CreationDate, ExpirationDate time.Time
		TeamIdentifier               []string
		ProvisionedDevices           []string
		DeveloperCertificates        [][]byte
		Entitlements                 map[string]any
	}
	if _, err := plist.Unmarshal(raw[from:to+len("</plist>")], &v); err != nil {
		return Permit{}, fail(Broken, err, "사용 허가")
	}
	p := Permit{ID: v.UUID, Made: v.CreationDate, Until: v.ExpirationDate, Phones: v.ProvisionedDevices, Certs: v.DeveloperCertificates, Raw: raw}
	if len(v.TeamIdentifier) > 0 {
		p.Team = v.TeamIdentifier[0]
	}
	if id, _ := v.Entitlements["application-identifier"].(string); id != "" {
		_, p.App, _ = strings.Cut(id, ".") // 맨 앞은 팀 번호다
	}
	if p.ID == "" || p.App == "" || p.Until.IsZero() {
		return Permit{}, fail(Broken, nil, "사용 허가에 빠진 것이 있음")
	}
	return p, nil
}

// Covers 는 이 기기가 허가에 들어 있는지 본다.
func (p Permit) Covers(udid string) bool {
	flat := func(s string) string { return strings.ToLower(strings.ReplaceAll(s, "-", "")) }
	for _, d := range p.Phones {
		if flat(d) == flat(udid) {
			return true
		}
	}
	return false
}

// Permits 는 아이폰에 들어 있는 허가들이다.
func (p *Phone) Permits() ([]Permit, error) {
	var r struct {
		Status  int64
		Payload [][]byte
	}
	if err := p.askPermits(map[string]any{"MessageType": "CopyAll"}, &r); err != nil {
		return nil, err
	}
	if r.Status != 0 {
		return nil, fail(Refused, nil, "사용 허가 목록 0x%08x", uint32(r.Status))
	}
	var out []Permit
	for _, raw := range r.Payload {
		if x, err := ParsePermit(raw); err == nil {
			out = append(out, x)
		}
	}
	return out, nil
}

// PutPermit 은 새 허가를 넣는다. 아이폰이 받지 않으면 그 번호를 오류에 적는다(0xe8008024 는 애플이 그 계정의 앱을 막은 것이다).
func (p *Phone) PutPermit(raw []byte) error {
	var r struct{ Status int64 }
	if err := p.askPermits(map[string]any{"MessageType": "Install", "Profile": raw}, &r); err != nil {
		return err
	}
	if r.Status != 0 {
		return fail(Refused, nil, "아이폰이 사용 허가를 받지 않음 0x%08x", uint32(r.Status))
	}
	return nil
}

// DropPermit 은 허가 하나를 치운다.
func (p *Phone) DropPermit(id string) error {
	var r struct{ Status int64 }
	if err := p.askPermits(map[string]any{"MessageType": "Remove", "ProfileID": id}, &r); err != nil {
		return err
	}
	if r.Status != 0 {
		return fail(Refused, nil, "사용 허가를 치우지 못함 0x%08x", uint32(r.Status))
	}
	return nil
}

func (p *Phone) askPermits(m map[string]any, out any) error {
	c, err := p.service("com.apple.misagent")
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(40 * time.Second))
	m["ProfileType"] = "Provisioning"
	l := newLink(c)
	if err = l.write(m, false); err != nil {
		return err
	}
	return l.read(out)
}

// AppInfo 는 아이폰에 설치된 앱 하나다.
type AppInfo struct{ ID, Version, Build string }

// AppsLike 는 번호가 이렇게 시작하는 앱들이다.
func (p *Phone) AppsLike(head string) ([]AppInfo, error) {
	c, err := p.service("com.apple.mobile.installation_proxy")
	if err != nil {
		return nil, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(60 * time.Second))
	l := newLink(c)
	if err = l.write(map[string]any{"Command": "Browse", "ClientOptions": map[string]any{"ApplicationType": "User", "ReturnAttributes": []string{"CFBundleIdentifier", "CFBundleShortVersionString", "CFBundleVersion"}}}, false); err != nil {
		return nil, err
	}
	var out []AppInfo
	for {
		var m struct {
			Status, Error string
			CurrentList   []map[string]any
		}
		if err = l.read(&m); err != nil {
			return nil, err
		}
		if m.Error != "" {
			return nil, fail(Refused, nil, "앱 목록 %s", m.Error)
		}
		for _, a := range m.CurrentList {
			if id := text(a["CFBundleIdentifier"]); strings.HasPrefix(id, head) {
				out = append(out, AppInfo{id, text(a["CFBundleShortVersionString"]), text(a["CFBundleVersion"])})
			}
		}
		if m.Status == "Complete" {
			return out, nil
		}
	}
}
