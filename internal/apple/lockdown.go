package apple

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"time"

	"howett.net/plist"

	"movebox/internal/phone"
)

// LockdownPort 는 관리 창구의 자리다. 시험할 때만 바꾼다.
var LockdownPort = 62078

// Phone 은 신뢰까지 마친 아이폰이다. 여러 고루틴에서 함께 써도 된다.
type Phone struct {
	Device  Device
	Name    string // 아이폰에 지어 둔 이름
	Model   string // iPhone14,2 같은 모델 번호
	Version string // iOS 버전
	pair    *pairRecord
	cert    tls.Certificate
}

// lockdown 은 아이폰의 관리 창구와 나누는 대화 하나다.
type lockdown struct{ c net.Conn }

func (l *lockdown) ask(request string, more map[string]any, out any) error {
	m := map[string]any{"Label": "MoveBox", "Request": request}
	for k, v := range more {
		m[k] = v
	}
	body, err := plist.Marshal(m, plist.XMLFormat)
	if err != nil {
		return err
	}
	_ = l.c.SetDeadline(time.Now().Add(20 * time.Second))
	defer l.c.SetDeadline(time.Time{})
	packet := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	if _, err = l.c.Write(append(packet, body...)); err != nil {
		return fail(Unplugged, err, "%s", request)
	}
	var size [4]byte
	if _, err = io.ReadFull(l.c, size[:]); err != nil {
		return fail(Unplugged, err, "%s", request)
	}
	n := binary.BigEndian.Uint32(size[:])
	if n > 16<<20 {
		return fail(Broken, nil, "%s 응답 크기 %d", request, n)
	}
	reply := make([]byte, n)
	if _, err = io.ReadFull(l.c, reply); err != nil {
		return fail(Unplugged, err, "%s", request)
	}
	var trouble struct{ Error string }
	if _, err = plist.Unmarshal(reply, &trouble); err != nil {
		return fail(Broken, err, "%s 응답", request)
	}
	switch trouble.Error {
	case "":
	case "InvalidHostID", "InvalidPairRecord", "PairingDialogResponsePending", "UserDeniedPairing", "InvalidConnection", "NotPaired":
		return fail(NotPaired, nil, "%s", trouble.Error)
	case "PasswordProtected", "DeviceLocked", "EscrowLocked":
		return fail(Locked, nil, "%s", trouble.Error)
	default:
		return fail(Refused, nil, "%s %s", request, trouble.Error)
	}
	if out != nil {
		if _, err = plist.Unmarshal(reply, out); err != nil {
			return fail(Broken, err, "%s 응답", request)
		}
	}
	return nil
}

// Open 은 아이폰과 신뢰를 확인하고 이름과 버전을 읽는다.
func Open(d Device) (*Phone, error) {
	pair, err := readPair(d.UDID)
	if err != nil {
		return nil, err
	}
	p := &Phone{Device: d, pair: pair}
	if p.cert, err = certificate(pair); err != nil {
		return nil, fail(NotPaired, err, "열쇠")
	}
	l, err := p.session()
	if err != nil {
		return nil, err
	}
	defer l.c.Close()
	for key, field := range map[string]*string{"DeviceName": &p.Name, "ProductType": &p.Model, "ProductVersion": &p.Version} {
		var v struct{ Value string }
		if l.ask("GetValue", map[string]any{"Key": key}, &v) == nil {
			*field = v.Value
		}
	}
	if p.Name == "" {
		p.Name = "iPhone"
	}
	return p, nil
}

// Usage 는 저장 공간이다. 아이폰의 설정 화면은 필요할 때 iOS 가 스스로 비울 수 있는 자리까지 남은 것으로 치므로 그 값을 쓴다.
// 파일 창구가 말하는 남은 자리(Space)에는 그것이 빠져 있어 설정 화면보다 적게 보인다.
// TotalDataAvailable 은 이름과 달리 남은 자리가 아니다. 거의 찬 아이폰(iOS 26)에서도 225GB 라고 답했다.
func (p *Phone) Usage() (total, free int64, all map[string]int64, err error) {
	l, err := p.session()
	if err != nil {
		return 0, 0, nil, err
	}
	defer l.c.Close()
	var v struct{ Value map[string]any }
	if err = l.ask("GetValue", map[string]any{"Domain": "com.apple.disk_usage"}, &v); err != nil {
		return 0, 0, nil, err
	}
	all = map[string]int64{}
	for k, x := range v.Value {
		switch n := x.(type) {
		case uint64:
			all[k] = int64(n)
		case int64:
			all[k] = n
		}
	}
	total = all["TotalDiskCapacity"]
	if free = max(all["AmountRestoreAvailable"], all["AmountDataAvailable"]); free <= 0 {
		free = all["TotalDataAvailable"]
	}
	if total <= 0 || free <= 0 || free > total {
		return 0, 0, all, fail(Broken, nil, "저장 공간의 답을 알 수 없음")
	}
	return total, free, all, nil
}

func certificate(pair *pairRecord) (tls.Certificate, error) {
	certBlock, _ := pem.Decode(pair.HostCertificate)
	keyBlock, _ := pem.Decode(pair.HostPrivateKey)
	if certBlock == nil || keyBlock == nil {
		return tls.Certificate{}, errors.New("PEM 이 아님")
	}
	out := tls.Certificate{Certificate: [][]byte{certBlock.Bytes}}
	if key, err := x509.ParsePKCS1PrivateKey(keyBlock.Bytes); err == nil {
		out.PrivateKey = key
		return out, nil
	}
	key, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		return tls.Certificate{}, err
	}
	out.PrivateKey = key
	return out, nil
}

// secure 는 신뢰할 때 나눈 열쇠로 연결을 암호화한다. 아이폰은 스스로 만든 인증서를 쓰므로 이름은 확인하지 않는다(케이블로 연결된 기기다).
func (p *Phone) secure(c net.Conn, old bool) (net.Conn, error) {
	conf := &tls.Config{
		InsecureSkipVerify:   true,
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &p.cert, nil },
	}
	if old { // 옛 iOS 는 옛 암호 방식만 안다
		conf.MinVersion = tls.VersionTLS10
		for _, s := range append(tls.CipherSuites(), tls.InsecureCipherSuites()...) {
			conf.CipherSuites = append(conf.CipherSuites, s.ID)
		}
	}
	t := tls.Client(c, conf)
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	if err := t.Handshake(); err != nil {
		c.Close()
		return nil, fail(Refused, err, "암호화")
	}
	_ = c.SetDeadline(time.Time{})
	return t, nil
}

// session 은 관리 창구를 새로 연다. 아이폰은 가만히 두면 대화를 끊으므로 필요할 때마다 연다.
func (p *Phone) session() (*lockdown, error) {
	l, err := p.openSession(false)
	if CodeOf(err) == Refused {
		if again, e := p.openSession(true); e == nil {
			return again, nil
		}
	}
	return l, err
}

func (p *Phone) openSession(old bool) (*lockdown, error) {
	c, err := p.Device.connect(LockdownPort)
	if err != nil {
		return nil, err
	}
	l := &lockdown{c}
	if err = l.ask("QueryType", nil, nil); err != nil {
		c.Close()
		return nil, err
	}
	var r struct{ EnableSessionSSL bool }
	if err = l.ask("StartSession", map[string]any{"HostID": p.pair.HostID, "SystemBUID": p.pair.SystemBUID}, &r); err != nil {
		c.Close()
		return nil, err
	}
	if r.EnableSessionSSL {
		if l.c, err = p.secure(c, old); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// service 는 아이폰 안의 일꾼 하나를 불러 연결한다.
func (p *Phone) service(name string) (net.Conn, error) {
	l, err := p.session()
	if err != nil {
		return nil, err
	}
	defer l.c.Close()
	var r struct {
		Port             int
		EnableServiceSSL bool
	}
	want := map[string]any{"Service": name}
	err = l.ask("StartService", want, &r)
	if CodeOf(err) == Locked && len(p.pair.EscrowBag) > 0 { // 신뢰할 때 받은 봉투를 함께 보이면 화면이 잠겨 있어도 열어 준다
		want["EscrowBag"] = p.pair.EscrowBag
		if l2, e := p.session(); e == nil {
			defer l2.c.Close()
			err = l2.ask("StartService", want, &r)
		}
	}
	if err != nil {
		return nil, err
	}
	c, err := p.Device.connect(r.Port)
	if err != nil || !r.EnableServiceSSL {
		return c, err
	}
	s, err := p.secure(c, false)
	if err == nil {
		return s, nil
	}
	if err = l.ask("StartService", want, &r); err != nil { // 옛 방식으로 한 번 더
		return nil, err
	}
	if c, err = p.Device.connect(r.Port); err != nil {
		return nil, err
	}
	return p.secure(c, true)
}

// Files 는 사진 폴더(DCIM)가 있는 파일 창구를 연다. patience 동안 아무 답이 없으면 끊긴 것으로 본다.
func (p *Phone) Files(patience time.Duration) (*AFC, error) {
	c, err := p.service("com.apple.afc")
	if err != nil {
		return nil, err
	}
	return newAFC(c, patience), nil
}

// Port 는 옮기는 쪽이 쓰는 파일 창구다.
func (p *Phone) Port(patience time.Duration) (phone.Port, error) {
	a, err := p.Files(patience)
	if err != nil {
		return nil, err
	}
	return a, nil
}

// Traits 는 아이폰의 솜씨다.
func (p *Phone) Traits() phone.Traits {
	return phone.Traits{Lanes: 3, Ahead: 4, ReadAt: true, Hash: true}
}
