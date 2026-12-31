package cloud

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// 연결을 허락한 아이폰마다 열쇠가 하나씩 있다. 열쇠는 이 PC 의 사용자 폴더에만 둔다.
//
// QR 에 든 것은 그 열쇠가 아니라 열쇠를 받아 가는 표다. 먼저 찍은 아이폰 한 대가 표로 제 열쇠를 받아 가고, 그 열쇠로 한 번 들어오면 표는 없어진다.
// 그래서 누가 화면의 QR 을 몰래 찍어 두었어도, 연결을 마친 뒤에는 그것으로 들어올 수 없다.

// Key 는 아이폰 한 대의 열쇠다.
type Key struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
	Name   string `json:"name"`   // 아이폰의 이름
	Device string `json:"device"` // 앱이 스스로 정한 번호
	Made   int64  `json:"made"`
	Seen   int64  `json:"seen"`
	Way    string `json:"way"`             // 마지막으로 연결한 길: cable, lan, out
	Phone  string `json:"phone,omitempty"` // 케이블로 온 적이 있으면 그 아이폰의 번호
	Near   string `json:"near,omitempty"`  // 같은 Wi-Fi 에서 마지막으로 온 자리. PC 가 이 아이폰을 부를 때 쓴다
	Offer  bool   `json:"offer,omitempty"` // QR 에 든 표. 제 열쇠를 받아 가는 데에만 쓴다
	From   string `json:"from,omitempty"`  // 이 열쇠를 받아 갈 때 쓴 표. 이 열쇠로 처음 들어오면 표를 없애고 비운다
}

// old 는 더 쓸 수 없는 것인지 본다: 기한이 지난 표, 받아 가 놓고 한 번도 쓰지 않은 열쇠.
func (x Key) old() bool {
	return (x.Offer || x.From != "") && time.Since(time.Unix(x.Made, 0)) > offerLife
}

type ring struct {
	Server string `json:"server"`
	Keys   []Key  `json:"keys"`
}

type keyring struct {
	mu      sync.Mutex
	name    string
	ring    ring
	saved   time.Time
	noticed time.Time
	refused int
}

const offerLife = 10 * time.Minute // QR 도, 받아 가 놓고 쓰지 않은 열쇠도 이만큼만 쓸 수 있다

func openKeys(home string) (*keyring, error) {
	k := &keyring{name: in(home, "keys.json")}
	if b, err := os.ReadFile(k.name); err == nil {
		_ = json.Unmarshal(b, &k.ring)
	}
	// 껐다 켰으면 화면에 떠 있던 QR 은 없다
	k.ring.Keys = slices.DeleteFunc(k.ring.Keys, func(x Key) bool { return x.Offer || x.Device == "" || x.old() })
	if k.ring.Server == "" {
		k.ring.Server = random(8)
		return k, k.save()
	}
	return k, nil
}

func (k *keyring) save() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.write()
}

func (k *keyring) write() error {
	b, err := json.MarshalIndent(k.ring, "", " ")
	if err != nil {
		return err
	}
	k.saved = time.Now()
	return writeWhole(k.name, b)
}

func (k *keyring) server() string { return k.ring.Server }

func (k *keyring) find(id string) *Key {
	for i := range k.ring.Keys {
		if k.ring.Keys[i].ID == id {
			return &k.ring.Keys[i]
		}
	}
	return nil
}

func (k *keyring) secret(id string) (string, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	key := k.find(id)
	if key == nil || key.old() {
		return "", false
	}
	return key.Secret, true
}

// standing 은 서명이 맞은 열쇠가 지금도 있는지, QR 의 표인지 본다. 서명을 확인하는 사이에 없어졌을 수도 있다.
func (k *keyring) standing(id string) (known, offer bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	key := k.find(id)
	return key != nil, key != nil && key.Offer
}

func newKey() Key {
	raw := make([]byte, 30)
	_, _ = rand.Read(raw)
	return Key{ID: "MB" + strings.ToUpper(random(9)), Secret: base64.RawURLEncoding.EncodeToString(raw), Made: time.Now().Unix()}
}

// offer 는 QR 에 넣을 새 표를 만든다. 앞서 보여 준 QR 은 못 쓰게 된다.
func (k *keyring) offer() (Key, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	key := newKey()
	key.Offer = true
	k.ring.Keys = append(slices.DeleteFunc(k.ring.Keys, func(x Key) bool { return x.Offer || x.old() }), key)
	return key, k.write()
}

// pair 는 QR 을 찍은 아이폰에 제 열쇠를 준다. 먼저 온 한 대만 받을 수 있다.
// 대답이 가다가 끊겼을 수 있으므로, 열쇠를 쓰기 전에 같은 아이폰이 다시 청하면 새로 준다. 앞에 준 것은 버린다.
func (k *keyring) pair(id, device string) (Key, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	offer := k.find(id)
	if offer == nil || !offer.Offer || offer.old() || device == "" || len(device) > 100 || offer.Device != "" && offer.Device != device {
		return Key{}, errNoKey
	}
	offer.Device = device
	key := newKey()
	key.Device, key.From = device, id
	k.ring.Keys = append(slices.DeleteFunc(k.ring.Keys, func(x Key) bool { return x.From == id }), key)
	return key, k.write()
}

func (k *keyring) drop(id string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.ring.Keys = slices.DeleteFunc(k.ring.Keys, func(x Key) bool { return x.ID == id })
	return k.write()
}

func (k *keyring) list() []Key {
	k.mu.Lock()
	defer k.mu.Unlock()
	var out []Key
	for _, x := range k.ring.Keys {
		if !x.Offer && x.From == "" {
			x.Secret = ""
			out = append(out, x)
		}
	}
	return out
}

// phone 은 앱이 스스로 정한 번호로 그 아이폰의 진짜 번호를 찾는다. 케이블로 온 적이 없으면 모른다.
func (k *keyring) phone(device string) string {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, x := range k.ring.Keys {
		if x.Device == device && device != "" && !x.Offer {
			return x.Phone
		}
	}
	return ""
}

// called 는 이 번호의 아이폰을 부르는 이름이다.
func (k *keyring) called(device string) string {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, x := range k.ring.Keys {
		if x.Device == device && !x.Offer {
			return x.Name
		}
	}
	return ""
}

// seen 은 어느 아이폰이 언제 왔는지 적는다. 받아 간 열쇠로 처음 온 것이면 연결이 끝난 것이다. 그 QR 과, 이 아이폰이 전에 쓰던 열쇠를 버린다.
func (k *keyring) seen(id string, r *http.Request, h Host) {
	name, _ := url.QueryUnescape(r.Header.Get("X-Movebox-Name"))
	device := r.Header.Get("X-Movebox-Device")
	k.mu.Lock()
	key := k.find(id)
	if key == nil {
		k.mu.Unlock()
		return
	}
	now := time.Now()
	paired := key.From != ""
	if paired {
		from, own := key.From, key.Device
		key.From = ""
		k.ring.Keys = slices.DeleteFunc(k.ring.Keys, func(x Key) bool { return x.ID == from || x.ID != id && x.Device == own })
		key = k.find(id)
	}
	if name != "" && name != key.Name && device == key.Device {
		key.Name = name[:min(len(name), 200)]
	}
	key.Seen = now.Unix()
	switch phone, cable := strings.CutPrefix(r.RemoteAddr, "cable:"); { // internal/apple/cable.go 가 붙인 자리
	case cable:
		key.Way, key.Phone = "cable", phone
	case r.TLS != nil && nearby(r.RemoteAddr):
		key.Way = "lan"
		key.Near, _, _ = net.SplitHostPort(r.RemoteAddr)
	default:
		key.Way = "out"
	}
	shown := key.Name
	if paired || now.Sub(k.saved) > time.Minute {
		_ = k.write()
	}
	k.mu.Unlock()
	if paired {
		h.Log("앱 서버: 새 아이폰이 연결됨 · %s", shown)
		h.Paired(shown)
	}
}

// nearby 는 같은 공유기 안의 자리인지 본다.
func nearby(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	host, _, _ = strings.Cut(host, "%")
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast())
}

// wrong 은 맞지 않는 열쇠로 온 것을 막았다고 적는다. 밖에서 열어 두면 온갖 기계가 두드려 보므로 한 시간에 한 번만 적는다.
func (k *keyring) wrong(r *http.Request, h Host) {
	k.mu.Lock()
	k.refused++
	n, tell := k.refused, time.Since(k.noticed) > time.Hour
	if tell {
		k.noticed = time.Now()
	}
	k.mu.Unlock()
	if tell {
		h.Log("앱 서버: 맞는 열쇠 없이 온 것을 막음 · %s · 지금까지 %d번", r.RemoteAddr, n)
	}
}

// certificate 는 이 PC 의 인증서를 읽거나 만든다. 앱은 QR 로 받은 지문과 같은 인증서만 믿으므로, 같은 Wi-Fi 의 다른 사람이 엿보거나 끼어들 수 없다.
func certificate(home string) (tls.Certificate, string, error) {
	certFile, keyFile := in(home, "cert.pem"), in(home, "key.pem")
	c, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return c, "", err
		}
		serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
		t := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "MoveBox"}, DNSNames: []string{"movebox.local"},
			NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().AddDate(20, 0, 0),
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true}
		der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
		if err != nil {
			return c, "", err
		}
		secret, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return c, "", err
		}
		if err = writeWhole(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: secret})); err != nil {
			return c, "", err
		}
		if err = writeWhole(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})); err != nil {
			return c, "", err
		}
		if c, err = tls.LoadX509KeyPair(certFile, keyFile); err != nil {
			return c, "", err
		}
	}
	sum := sha256.Sum256(c.Certificate[0])
	return c, base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// Addresses 는 같은 Wi-Fi 의 아이폰이 이 PC 를 부를 수 있는 자리들이다. 인터넷으로 나가는 길에 있는 것을 맨 앞에 둔다.
func Addresses() (out []string) {
	if c, err := net.Dial("udp4", "8.8.8.8:53"); err == nil { // 보내는 것은 없다. 어느 길로 나가는지만 묻는다
		if a, ok := c.LocalAddr().(*net.UDPAddr); ok && a.IP.IsPrivate() {
			out = append(out, a.IP.String())
		}
		c.Close()
	}
	all, _ := net.Interfaces()
	for _, i := range all {
		if i.Flags&net.FlagUp == 0 || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		low := strings.ToLower(i.Name)
		if strings.Contains(low, "vethernet") || strings.Contains(low, "vmware") || strings.Contains(low, "virtualbox") || strings.Contains(low, "docker") {
			continue
		}
		list, _ := i.Addrs()
		for _, a := range list {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() && !slices.Contains(out, n.IP.String()) {
				out = append(out, n.IP.String())
			}
		}
	}
	return out[:min(len(out), 4)]
}

// Link 는 QR 에 넣는 글이다. 아이폰의 카메라로 찍으면 앱이 열린다.
func (s *Server) Link() (string, error) {
	key, err := s.keys.offer()
	if err != nil {
		return "", err
	}
	s.mu.RLock()
	port, outside := s.port, s.outside
	s.mu.RUnlock()
	at := []string{}
	for _, a := range Addresses() {
		at = append(at, net.JoinHostPort(a, itoa(port)))
	}
	b, err := json.Marshal(map[string]any{"v": 1, "t": "pc", "n": s.host.Name(), "i": s.keys.server(), "a": at, "u": outside, "f": s.print, "k": key.ID, "s": key.Secret})
	if err != nil {
		return "", err
	}
	return "movebox://pair?d=" + base64.RawURLEncoding.EncodeToString(b), nil
}

// Keys 는 연결을 허락한 아이폰들이다. 비밀 글자는 뺀다.
func (s *Server) Keys() []Key { return s.keys.list() }

// Forget 은 아이폰 한 대의 연결을 끊는다.
func (s *Server) Forget(id string) error { return s.keys.drop(id) }
