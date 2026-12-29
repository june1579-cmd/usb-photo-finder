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

// Key 는 아이폰 한 대의 열쇠다.
type Key struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
	Name   string `json:"name"`   // 아이폰의 이름
	Device string `json:"device"` // 앱이 스스로 정한 번호. 비어 있으면 아직 아무도 쓰지 않은 QR 이다
	Made   int64  `json:"made"`
	Seen   int64  `json:"seen"`
	Way    string `json:"way"` // 마지막으로 연결한 길: lan, out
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
}

const offerLife = 10 * time.Minute // QR 은 이만큼만 쓸 수 있다

func openKeys(home string) (*keyring, error) {
	k := &keyring{name: in(home, "keys.json")}
	if b, err := os.ReadFile(k.name); err == nil {
		_ = json.Unmarshal(b, &k.ring)
	}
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
	if key == nil || key.Device == "" && time.Since(time.Unix(key.Made, 0)) > offerLife {
		return "", false
	}
	return key.Secret, true
}

// offer 는 QR 에 넣을 새 열쇠를 만든다. 앞서 보여 준 QR 가운데 아무도 쓰지 않은 것은 버린다.
func (k *keyring) offer() (Key, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.ring.Keys = slices.DeleteFunc(k.ring.Keys, func(x Key) bool { return x.Device == "" })
	raw := make([]byte, 30)
	_, _ = rand.Read(raw)
	key := Key{ID: "MB" + strings.ToUpper(random(9)), Secret: base64.RawURLEncoding.EncodeToString(raw), Made: time.Now().Unix()}
	k.ring.Keys = append(k.ring.Keys, key)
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
		if x.Device != "" {
			x.Secret = ""
			out = append(out, x)
		}
	}
	return out
}

// seen 은 어느 아이폰이 언제 왔는지 적는다. QR 을 처음 쓴 아이폰이 그 열쇠의 주인이 된다.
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
	paired := key.Device == ""
	if paired {
		if key.Device = device; device == "" {
			key.Device = "?"
		}
	}
	if name != "" && name != key.Name && device == key.Device {
		key.Name = name[:min(len(name), 200)]
	}
	key.Seen = now.Unix()
	if key.Way = "lan"; r.TLS == nil || !nearby(r.RemoteAddr) {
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

func nearby(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast())
}

// wrong 은 맞지 않는 열쇠로 온 것을 가끔 적는다.
func (k *keyring) wrong(r *http.Request) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if time.Since(k.noticed) > time.Minute {
		k.noticed = time.Now()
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
