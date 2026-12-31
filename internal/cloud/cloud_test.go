package cloud

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gen2brain/h265/heic"
)

type testHost struct {
	total, free    atomic.Int64
	paired, behind atomic.Int64
	asked          []BackupAsk
	t              *testing.T
}

func (h *testHost) Name() string    { return "PC" }
func (h *testHost) Lang() string    { return "ko" }
func (h *testHost) Version() string { return "1" }
func (h *testHost) Paired(string)   { h.paired.Add(1) }
func (h *testHost) Signed(phone string) *Signed {
	if phone != "00008110-TEST" {
		return nil
	}
	return &Signed{App: "app.movebox.personal.ABCDE12345", Until: 1798700000}
}
func (h *testHost) Behind()               { h.behind.Add(1) }
func (h *testHost) Stay()                 {}
func (h *testHost) Space() (int64, int64) { return h.total.Load(), h.free.Load() }
func (h *testHost) Backup(a BackupAsk) Backup {
	if a.Do != "" {
		h.asked = append(h.asked, a)
	}
	return Backup{State: "none"}
}
func (h *testHost) Log(f string, a ...any) { h.t.Logf(f, a...) }

type rig struct {
	*testing.T
	s    *Server
	h    *testHost
	dir  string
	web  *httptest.Server
	id   string
	pass string
}

func start(t *testing.T, dir string) *rig {
	h := &testHost{t: t}
	h.total.Store(1e12)
	h.free.Store(5e11)
	s, err := New(filepath.Join(dir, "home"), h)
	if err != nil {
		t.Fatal(err)
	}
	s.Use(Places{Photos: filepath.Join(dir, "아이폰 사진"), Files: filepath.Join(dir, "무브박스", "파일"), People: filepath.Join(dir, "무브박스", "연락처"), Inner: filepath.Join(dir, "무브박스", ".movebox")})
	o, err := s.keys.offer()
	if err != nil {
		t.Fatal(err)
	}
	k, err := s.keys.pair(o.ID, "시험 기기")
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(s)
	t.Cleanup(func() { web.Close(); s.Close() })
	return &rig{t, s, h, dir, web, k.ID, k.Secret}
}

func (g *rig) ask(method, target string, body []byte, head map[string]string) (int, []byte, http.Header) {
	g.Helper()
	path, query, _ := strings.Cut(target, "?")
	u := g.web.URL + escape(path, false)
	if query != "" {
		u += "?" + query
	}
	r, err := http.NewRequest(method, u, bytes.NewReader(body))
	if err != nil {
		g.Fatal(err)
	}
	for k, v := range head {
		r.Header.Set(k, v)
	}
	sum := sha256.Sum256(body)
	Sign(r, g.id, g.pass, hex.EncodeToString(sum[:]), time.Now())
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		g.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, out, res.Header
}

func (g *rig) must(method, target string, body []byte, head map[string]string) []byte {
	g.Helper()
	code, out, _ := g.ask(method, target, body, head)
	if code/100 != 2 {
		g.Fatalf("%s %s → %d %s", method, target, code, out)
	}
	return out
}

func picture(w, h, seed int) image.Image {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.Set(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), uint8(seed * 40), 255})
		}
	}
	return m
}

func noise(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

// 조각의 크기를 미리 알려 준 올리기: 순서가 뒤바뀌고, 도중에 무브박스를 껐다 켜고, 조각 하나를 다시 보내도 원본과 같다.
func TestPieces(t *testing.T) {
	dir := t.TempDir()
	g := start(t, dir)
	const piece = 1 << 20
	data := noise(3*piece + 12345)
	at := time.Date(2026, 12, 29, 11, 30, 0, 0, time.Local)
	var began struct{ UploadId string }
	key := "/movebox/photos/2026-12/20261229_113000_IMG_0002.MOV"
	if err := xml.Unmarshal(g.must("POST", key+"?uploads=", nil, map[string]string{"X-Movebox-Piece": fmt.Sprint(piece), "X-Movebox-Time": fmt.Sprint(at.UnixMilli()), "If-None-Match": "*"}), &began); err != nil {
		t.Fatal(err)
	}
	cut := func(n int) []byte { return data[(n-1)*piece : min(n*piece, len(data))] }
	send := func(g *rig, n int) string {
		_, _, h := g.ask("PUT", fmt.Sprintf("%s?partNumber=%d&uploadId=%s", key, n, began.UploadId), cut(n), nil)
		return h.Get("ETag")
	}
	tags := map[int]string{3: send(g, 3), 1: send(g, 1)}
	if code, _, _ := g.ask("PUT", fmt.Sprintf("%s?partNumber=2&uploadId=%s", key, began.UploadId), noise(piece+1), nil); code != 400 {
		t.Fatalf("너무 큰 조각을 받음: %d", code)
	}
	again := start(t, dir) // 껐다 켬
	again.id, again.pass = g.id, g.pass
	if list := string(again.must("GET", key+"?uploadId="+began.UploadId, nil, nil)); !strings.Contains(list, "<PartNumber>1<") || strings.Contains(list, "<PartNumber>2<") {
		t.Fatal("받은 조각을 기억하지 못함", list)
	}
	done := func() (int, []byte) {
		var b strings.Builder
		b.WriteString("<CompleteMultipartUpload>")
		for n := 1; n <= 4; n++ {
			fmt.Fprintf(&b, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", n, tags[n])
		}
		code, out, _ := again.ask("POST", key+"?uploadId="+began.UploadId, []byte(b.String()+"</CompleteMultipartUpload>"), nil)
		return code, out
	}
	if code, _ := done(); code != 400 {
		t.Fatal("조각이 빠졌는데 끝냄", code)
	}
	tags[2], tags[4], tags[3] = send(again, 2), send(again, 4), send(again, 3)
	if code, out := done(); code != 200 {
		t.Fatal(code, string(out))
	}
	file := filepath.Join(dir, "아이폰 사진", "2026-12", "20261229_113000_IMG_0002.MOV")
	got, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal("내용이 다름", err, len(got))
	}
	if st, _ := os.Stat(file); !st.ModTime().Equal(at) {
		t.Fatal("찍은 때가 아님", st.ModTime())
	}
	if left, _ := os.ReadDir(filepath.Join(dir, "아이폰 사진", ".movebox", "in")); len(left) != 0 {
		t.Fatal("받던 것이 남음", left)
	}
	var sums []struct {
		K, H string
		N    int64
	}
	if err = json.Unmarshal(again.must("POST", "/x/sum", []byte(`{"keys":["photos/2026-12/20261229_113000_IMG_0002.MOV","photos/없음.jpg"]}`), nil), &sums); err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(data)
	if sums[0].H != hex.EncodeToString(want[:]) || sums[0].N != int64(len(data)) || sums[1].H != "" {
		t.Fatal("다시 읽은 검사값이 다름", sums)
	}
}

// 보낸 것과 다르게 도착하거나 도중에 끊기면 남기지 않는다.
func TestBroken(t *testing.T) {
	g := start(t, t.TempDir())
	r, _ := http.NewRequest("PUT", g.web.URL+"/movebox/files/a.bin", bytes.NewReader([]byte("다른 내용")))
	Sign(r, g.id, g.pass, strings.Repeat("ab", 32), time.Now())
	res, err := http.DefaultClient.Do(r)
	if err != nil || res.StatusCode != 400 {
		t.Fatal(res, err)
	}
	r, _ = http.NewRequest("PUT", g.web.URL+"/movebox/files/b.bin", io.LimitReader(rand.Reader, 1000))
	r.ContentLength = 2000
	Sign(r, g.id, g.pass, unsigned, time.Now())
	if res, err = http.DefaultClient.Do(r); err == nil && res.StatusCode == 200 {
		t.Fatal("반만 온 것을 받음")
	}
	g.h.free.Store(100 << 20)
	if code, out, _ := g.ask("PUT", "/movebox/files/c.bin", noise(1000), nil); code != 507 || !strings.Contains(string(out), "QuotaExceeded") {
		t.Fatal("꽉 찬 드라이브", code, string(out))
	}
	g.h.free.Store(0)
	g.h.total.Store(0)
	g.s.Use(Places{})
	if code, _, _ := g.ask("GET", "/movebox?list-type=2&prefix=files%2F", nil, nil); code != 503 {
		t.Fatal("드라이브가 빠졌는데", code)
	}
	var left []string
	for range 60 { // 끊긴 것을 치우는 일은 대답과 따로 끝난다
		left = nil
		filepath.WalkDir(g.dir, func(p string, d fs.DirEntry, err error) error {
			if strings.HasSuffix(p, ".movebox-part") || strings.HasSuffix(p, ".bin") {
				left = append(left, p)
			}
			return nil
		})
		if len(left) == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(left) > 0 {
		t.Error("찌꺼기가 남음", left)
	}
}

// 작은 사진을 만드는 일은 앱이 주고받는 동안 비켜 주되, 아주 멈추지는 않는다.
func TestYield(t *testing.T) {
	var s Server
	took := func() time.Duration { began := time.Now(); s.yield(400 * time.Millisecond); return time.Since(began) }
	if d := took(); d > 100*time.Millisecond {
		t.Fatal("한가한데 기다림", d)
	}
	s.live.Store(1)
	if d := took(); d < 350*time.Millisecond || d > 2*time.Second {
		t.Fatal("비켜 주지 않거나 너무 오래 기다림", d)
	}
	time.AfterFunc(100*time.Millisecond, func() { s.live.Store(0) })
	if d := took(); d > 350*time.Millisecond {
		t.Fatal("끝났는데 계속 기다림", d)
	}
}

func TestSigning(t *testing.T) {
	now := time.Now()
	secret := func(id string) (string, bool) { return "비밀", id == "나" }
	fresh := func(at time.Time) *http.Request {
		r := httptest.NewRequest("GET", "http://pc:1/movebox/files/%ED%95%9C%20%EA%B8%80%2B.txt?b=2&a=%2F+x&a=1", nil)
		Sign(r, "나", "비밀", unsigned, at)
		return r
	}
	if id, err := verify(fresh(now), now, secret); err != nil || id != "나" {
		t.Fatal(id, err)
	}
	for name, f := range map[string]func(r *http.Request){
		"다른 주소":  func(r *http.Request) { r.URL.Path += "x" },
		"다른 물음":  func(r *http.Request) { r.URL.RawQuery += "&c=1" },
		"다른 방법":  func(r *http.Request) { r.Method = "DELETE" },
		"다른 곳":   func(r *http.Request) { r.Host = "pc:2" },
		"서명 없음":  func(r *http.Request) { r.Header.Del("Authorization") },
		"검사값 바꿈": func(r *http.Request) { r.Header.Set("X-Amz-Content-Sha256", strings.Repeat("0", 64)) },
	} {
		r := fresh(now)
		if f(r); func() error { _, err := verify(r, now, secret); return err }() == nil {
			t.Error("막지 못함:", name)
		}
	}
	if _, err := verify(fresh(now.Add(-2*time.Hour)), now, secret); err != errSkewed {
		t.Error("오래된 요청:", err)
	}
}

func TestNames(t *testing.T) {
	p := Places{Files: "D", Photos: "P", Inner: "I"}
	for _, key := range []string{"files/질문은?.txt", "files/a:b*c.txt", "files/끝점.", "files/끝빈칸 ", "files/con.txt", "files/aux", "files/보통 이름.pdf", "files/가/나/다"} {
		at, err := p.path(key)
		if err != nil {
			t.Fatal(key, err)
		}
		name := filepath.Base(at)
		if strings.ContainsAny(name, `<>:"\|?*`) || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
			t.Errorf("Windows 에서 쓸 수 없음: %q → %q", key, name)
		}
		if back := keyName(name); back != key[strings.LastIndex(key, "/")+1:] {
			t.Errorf("되돌리지 못함: %q → %q → %q", key, name, back)
		}
	}
	if a, _ := p.path("files/\u1112\u1161\u11ab.txt"); filepath.Base(a) != "한.txt" {
		t.Error("풀어 쓴 한글을 모으지 못함", a)
	}
}

func (g *rig) ops() map[string]Op {
	b := newBook()
	if _, err := g.s.load(b); err != nil {
		g.Fatal(err)
	}
	out := map[string]Op{}
	for id, o := range b.photos {
		if b.alive(id) {
			out[id] = o
		}
	}
	return out
}

// 케이블로 옮겨 둔 사진이 앱의 목록에 오르고, 탐색기에서 지우면 빠지고, 기록이 쌓이면 하나로 합쳐진다.
func TestIndex(t *testing.T) {
	g := start(t, t.TempDir())
	folder := filepath.Join(g.dir, "아이폰 사진")
	n := 0
	save := func(at time.Time, name string, b []byte) {
		to := filepath.Join(folder, at.Format("2006-01"), at.Format("20060102_150405")+"_"+name)
		os.MkdirAll(filepath.Dir(to), 0o755)
		os.WriteFile(to, b, 0o644)
		os.Chtimes(to, at, at)
		n++
	}
	for i := range 24 {
		at := time.Date(2026, time.Month(10+i%3), 1+i, 9, 30, i, 0, time.Local)
		w, h := 1200, 900
		if i%5 == 0 {
			w, h = h, w
		}
		img, name := picture(w, h, i), fmt.Sprintf("IMG_%04d", i+1)
		var b bytes.Buffer
		switch {
		case i%4 == 1:
			if err := heic.Encode(&b, img); err != nil {
				t.Fatal(err)
			}
			save(at, name+".HEIC", b.Bytes())
		case i%8 == 3:
			png.Encode(&b, img)
			save(at, name+".PNG", b.Bytes())
		default:
			jpeg.Encode(&b, img, nil)
			save(at, name+".JPG", b.Bytes())
		}
		if i%6 == 1 { // 라이브 포토의 움직이는 부분
			save(at, name+".MOV", noise(2000))
		}
		if i == 2 {
			save(at, name+"_편집본.JPG", b.Bytes())
		}
	}
	os.WriteFile(filepath.Join(folder, "메모.txt"), []byte("사진이 아님"), 0o644)
	g.s.index.pass()
	ops := g.ops()
	if len(ops) == 0 || n == 0 {
		t.Fatal("목록이 비었음", n)
	}
	tiles, sized, live := 0, 0, 0
	for id, o := range ops {
		if len(o.Files) == 0 || o.Taken == 0 || !strings.HasPrefix(id, time.UnixMilli(o.Taken).Format("2006-01")+"/") || strings.HasPrefix(o.Name, "20") {
			t.Fatalf("기록이 이상함: %+v", o)
		}
		if o.Kind == 2 {
			live++
		}
		if o.W > 0 && o.H > 0 {
			sized++
		}
		if o.Thumb != nil {
			b := g.must("GET", "/movebox/"+o.Thumb.Key, nil, map[string]string{"Range": fmt.Sprintf("bytes=%d-%d", o.Thumb.At, o.Thumb.At+o.Thumb.N-1)})
			if int64(len(b)) != o.Thumb.N || b[0] != 0xFF || b[1] != 0xD8 {
				t.Fatal("작은 사진이 아님", id, len(b))
			}
			tiles++
		}
	}
	t.Logf("파일 %d개 → 사진 %d장 · 작은 사진 %d · 크기 %d · 라이브 %d", n, len(ops), tiles, sized, live)
	if len(ops) != 24 || tiles != 24 || sized != 24 || live != 4 {
		t.Error("작은 사진이나 크기가 빠짐")
	}
	before := g.logs()
	g.s.index.pass()
	if g.logs() != before {
		t.Error("바뀐 것이 없는데 또 적음")
	}
	var victim Op
	for _, o := range ops {
		victim = o
		break
	}
	for _, f := range victim.Files {
		at, _ := g.s.where().path(f.Key)
		os.Remove(at)
	}
	g.s.index.pass()
	if _, still := g.ops()[victim.ID]; still || len(g.ops()) != len(ops)-1 {
		t.Error("지운 사진이 목록에 남음")
	}
	if g.s.gather(g.s.index.book) != nil || g.logs() != 0 || len(g.ops()) != len(ops)-1 {
		t.Error("합친 뒤 달라짐", g.logs(), len(g.ops()))
	}
	// 앱이 올리는 중인 사진에는 끼어들지 않는다
	g.must("PUT", "/movebox/photos/2027-01/20270101_000000_IMG_9999.JPG", []byte("x"), nil)
	if again := g.s.index.pass(); !again || len(g.ops()) != len(ops)-1 {
		t.Error("앱보다 먼저 적음", again)
	}
}

func (g *rig) logs() int {
	list, _ := os.ReadDir(filepath.Join(g.dir, "무브박스", ".movebox", "log"))
	return len(list)
}

func TestExtras(t *testing.T) {
	g := start(t, t.TempDir())
	g.must("PUT", "/movebox/files/일/보고서.txt", []byte("보고"), nil)
	g.must("PUT", "/movebox/files/빈 폴더/.keep", nil, nil)
	if out := string(g.must("GET", "/movebox?list-type=2&delimiter=%2F&prefix=files%2F", nil, nil)); !strings.Contains(out, "빈 폴더/") {
		t.Error("빈 폴더가 보이지 않음", out)
	}
	g.must("POST", "/x/move", []byte(`{"from":"files/일/","to":"files/지난 일/"}`), nil)
	if code, _, _ := g.ask("POST", "/x/move", []byte(`{"from":"files/빈 폴더/","to":"files/지난 일/"}`), nil); code != 412 {
		t.Error("이미 있는 이름으로 옮김", code)
	}
	if string(g.must("GET", "/movebox/files/지난 일/보고서.txt", nil, nil)) != "보고" {
		t.Error("옮긴 폴더")
	}
	for _, bad := range []string{"files/", "files//", "files///", "files/./", "files/../", "photos/", "photos//", ".movebox/", ".movebox//", ".movebox/trash/../", "photos/2026-12/"} {
		if code, _, _ := g.ask("POST", "/x/drop", []byte(`{"prefix":"`+bad+`"}`), nil); code/100 == 2 {
			t.Error("지우면 안 되는 자리를 지움", bad)
		}
		if code, _, _ := g.ask("POST", "/x/move", []byte(`{"from":"`+bad+`","to":"files/옮긴 것/"}`), nil); code/100 == 2 {
			t.Error("옮기면 안 되는 자리를 옮김", bad)
		}
		if code, _, _ := g.ask("POST", "/x/move", []byte(`{"from":"files/지난 일/","to":"`+bad+`"}`), nil); code/100 == 2 {
			t.Error("옮기면 안 되는 자리로 옮김", bad)
		}
	}
	g.must("POST", "/x/move", []byte(`{"from":"files/지난 일/","to":".movebox/trash/2026-12-30/지난 일/"}`), nil)
	g.must("POST", "/x/move", []byte(`{"from":".movebox/trash/2026-12-30/지난 일/","to":"files/지난 일/"}`), nil)
	g.must("PUT", "/movebox/files/버릴 것/a.txt", []byte("a"), nil)
	g.must("POST", "/x/drop", []byte(`{"prefix":"files/버릴 것/"}`), nil)
	g.must("POST", "/x/drop", []byte(`{"prefix":".movebox/trash/"}`), nil)
	if string(g.must("GET", "/movebox/files/지난 일/보고서.txt", nil, nil)) != "보고" {
		t.Error("파일이 없어짐")
	}
	var sh struct{ Path, Token string }
	json.Unmarshal(g.must("POST", "/x/share", []byte(`{"title":"<b>모임</b>","days":7,"items":[{"key":"files/지난 일/보고서.txt","name":"보고서.txt"}]}`), nil), &sh)
	get := func(p string) (int, string) {
		res, err := http.Get(g.web.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if code, body := get(sh.Path); code != 200 || strings.Contains(body, "<b>모임") || !strings.Contains(body, "보고서.txt") {
		t.Error("공유 화면", code, body)
	}
	if _, body := get(sh.Path + "/d/0"); body != "보고" {
		t.Error("공유한 파일", body)
	}
	if _, body := get(sh.Path + "/zip"); !strings.HasPrefix(body, "PK") {
		t.Error("모두 받기")
	}
	if code, _ := get("/s/" + strings.Repeat("A", 22)); code != 404 {
		t.Error("없는 공유", code)
	}
	if code, _, _ := g.ask("POST", "/x/share", []byte(`{"days":7,"items":[{"key":"people/연락처.vcf"}]}`), nil); code/100 == 2 {
		t.Error("연락처를 공유함")
	}
	g.must("POST", "/x/share", []byte(`{"drop":"`+sh.Token+`"}`), nil)
	if code, _ := get(sh.Path); code != 404 {
		t.Error("그만둔 공유가 열림")
	}
	g.must("POST", "/x/backup", []byte(`{"do":"start","address":"1.2.3.4"}`), nil)
	if len(g.h.asked) != 1 || g.h.asked[0].Address != "127.0.0.1" {
		t.Error("백업할 아이폰의 자리는 앱이 적은 것이 아니라 연결해 온 자리다", g.h.asked)
	}
}

func (g *rig) scan() (id, secret string) { // 화면의 QR 을 찍는다
	link, err := g.s.Link()
	if err != nil {
		g.Fatal(err)
	}
	u, _ := url.Parse(link)
	raw, _ := base64.RawURLEncoding.DecodeString(u.Query().Get("d"))
	var l struct{ K, S string }
	if json.Unmarshal(raw, &l) != nil || l.K == "" || l.S == "" {
		g.Fatal("QR 을 읽지 못함", string(raw))
	}
	return l.K, l.S
}

// as 는 열쇠와 기기를 바꿔 가며 묻는다.
func (g *rig) as(id, secret, device, method, target string) (int, []byte) {
	g.Helper()
	other := *g
	other.id, other.pass = id, secret
	code, out, _ := other.ask(method, target, nil, map[string]string{"X-Movebox-Device": device, "X-Movebox-Name": url.QueryEscape("시험용 아이폰")})
	return code, out
}

func (g *rig) pair(id, secret, device string) (string, string) {
	g.Helper()
	code, out := g.as(id, secret, device, "POST", "/x/pair")
	var k struct{ K, S string }
	if json.Unmarshal(out, &k); code != 200 || k.K == "" || k.S == "" || k.K == id || k.S == secret {
		g.Fatal("열쇠를 받지 못함", code, string(out))
	}
	return k.K, k.S
}

// QR 은 먼저 찍은 한 대가 10분 안에 한 번만 쓸 수 있다. 누가 몰래 찍어 두었어도 연결을 마친 뒤에는 쓸모가 없다.
func TestPairing(t *testing.T) {
	g := start(t, t.TempDir())
	old, oldSecret := g.scan()
	qr, secret := g.scan()
	if code, _ := g.as(old, oldSecret, "내 아이폰", "POST", "/x/pair"); code != 403 {
		t.Error("새 QR 을 띄웠는데 앞의 것이 살아 있음", code)
	}
	// QR 에 든 것으로는 열쇠를 받아 가는 것 말고 아무것도 할 수 없다
	for _, what := range [][2]string{{"GET", "/x/info"}, {"GET", "/x/pair"}, {"GET", "/movebox?list-type=2"}, {"PUT", "/movebox/files/a.txt"}, {"DELETE", "/movebox/files/a.txt"}, {"POST", "/x/drop"}, {"POST", "/x/share"}, {"GET", "/x/pair/../info"}} {
		if code, out := g.as(qr, secret, "내 아이폰", what[0], what[1]); code != 403 {
			t.Error("QR 만으로 됨", what, code, string(out))
		}
	}
	if g.h.behind.Load() == 0 || g.h.paired.Load() != 0 {
		t.Error("옛 앱이 찍은 것을 알리지 않음", g.h.behind.Load(), g.h.paired.Load())
	}
	if code, _ := g.as(qr, secret, "", "POST", "/x/pair"); code != 403 {
		t.Error("이름 없는 기기에 줌", code)
	}
	lost, lostSecret := g.pair(qr, secret, "내 아이폰") // 이 대답은 가다가 끊겼다
	if code, _ := g.as(qr, secret, "남의 아이폰", "POST", "/x/pair"); code != 403 {
		t.Error("먼저 찍은 아이폰이 있는데 다른 기기에 줌", code)
	}
	if len(g.s.Keys()) != 0 {
		t.Error("아직 들어오지 않은 아이폰이 보임", g.s.Keys())
	}
	mine, mySecret := g.pair(qr, secret, "내 아이폰")
	if code, _ := g.as(lost, lostSecret, "내 아이폰", "GET", "/x/info"); code != 403 {
		t.Error("앞에 준 열쇠가 살아 있음", code)
	}
	if code, _ := g.as(mine, mySecret, "내 아이폰", "GET", "/x/info"); code != 200 {
		t.Fatal("받은 열쇠로 들어오지 못함", code)
	}
	for _, who := range []string{"내 아이폰", "남의 아이폰"} { // 연결이 끝났다
		for _, what := range [][2]string{{"POST", "/x/pair"}, {"GET", "/x/info"}, {"GET", "/movebox?list-type=2"}} {
			if code, _ := g.as(qr, secret, who, what[0], what[1]); code != 403 {
				t.Error("연결을 마쳤는데 QR 이 살아 있음", who, what, code)
			}
		}
	}
	keys := g.s.Keys()
	if len(keys) != 1 || keys[0].ID != mine || keys[0].Name != "시험용 아이폰" || keys[0].Secret != "" || g.h.paired.Load() != 1 {
		t.Fatalf("%+v %d", keys, g.h.paired.Load())
	}
	// 같은 아이폰이 다시 연결하면 전에 쓰던 열쇠는 버린다. 다른 아이폰의 것은 그대로다
	b, c := g.scan()
	her, herSecret := g.pair(b, c, "아내 아이폰")
	g.as(her, herSecret, "아내 아이폰", "GET", "/x/info")
	b, c = g.scan()
	next, nextSecret := g.pair(b, c, "내 아이폰")
	if code, _ := g.as(mine, mySecret, "내 아이폰", "GET", "/x/info"); code != 200 {
		t.Error("새 열쇠를 쓰기도 전에 쓰던 열쇠가 없어짐", code)
	}
	for _, x := range []struct {
		id, secret, device string
		want               int
	}{{next, nextSecret, "내 아이폰", 200}, {mine, mySecret, "내 아이폰", 403}, {her, herSecret, "아내 아이폰", 200}} {
		if code, _ := g.as(x.id, x.secret, x.device, "GET", "/x/info"); code != x.want {
			t.Error(x.device, x.id, code)
		}
	}
	// PC 가 앱을 언제까지 열리게 해 두었는지는, 케이블로 온 적이 있어 누구인지 아는 아이폰에만 알려 준다
	told := func(id, secret, device string) string {
		_, body := g.as(id, secret, device, "GET", "/x/info")
		var v struct{ Signed json.RawMessage }
		_ = json.Unmarshal(body, &v)
		return string(v.Signed)
	}
	if got := told(next, nextSecret, "내 아이폰"); got != "null" {
		t.Error("모르는 아이폰에 기한을 알려 줌", got)
	}
	g.s.keys.find(next).Phone = "00008110-TEST"
	if got := told(next, nextSecret, "내 아이폰"); got != `{"app":"app.movebox.personal.ABCDE12345","until":1798700000,"auto":false}` {
		t.Error("기한을 알려 주지 않음", got)
	}
	if got := told(her, herSecret, "아내 아이폰"); got != "null" {
		t.Error("다른 아이폰의 기한을 알려 줌", got)
	}
	// 기한
	b, c = g.scan()
	g.s.keys.find(b).Made -= 601
	if code, _ := g.as(b, c, "늦은 아이폰", "POST", "/x/pair"); code != 403 {
		t.Error("10분이 지난 QR 을 받음", code)
	}
	b, c = g.scan()
	idle, idleSecret := g.pair(b, c, "늦은 아이폰")
	g.s.keys.find(idle).Made -= 601
	if code, _ := g.as(idle, idleSecret, "늦은 아이폰", "GET", "/x/info"); code != 403 {
		t.Error("받아 가 놓고 10분 넘게 쓰지 않은 열쇠를 받음", code)
	}
	g.s.keys.find(next).Made -= 86400 * 400
	if code, _ := g.as(next, nextSecret, "내 아이폰", "GET", "/x/info"); code != 200 {
		t.Error("이미 연결한 아이폰은 기한이 없다", code)
	}
	// 껐다 켜면 QR 은 없어지고 아이폰은 남는다
	b, c = g.scan()
	k, err := openKeys(filepath.Join(g.dir, "home"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := k.secret(b); ok || len(k.list()) != 2 || k.server() != g.s.keys.server() {
		t.Error("껐다 켠 뒤", ok, k.list())
	}
	_ = c
	g.s.Forget(next)
	if code, _ := g.as(next, nextSecret, "내 아이폰", "GET", "/x/info"); code != 403 {
		t.Error("끊은 아이폰이 들어옴", code)
	}
}

// 같은 QR 을 여럿이 한꺼번에 써도 한 대만 들어온다.
func TestPairingRace(t *testing.T) {
	g := start(t, t.TempDir())
	for range 20 {
		qr, secret := g.scan()
		var in atomic.Int64
		var all sync.WaitGroup
		for n := range 12 {
			all.Add(1)
			go func() {
				defer all.Done()
				device := fmt.Sprint("기기 ", n)
				code, out := g.as(qr, secret, device, "POST", "/x/pair")
				var k struct{ K, S string }
				if json.Unmarshal(out, &k); code == 200 {
					if code, _ = g.as(k.K, k.S, device, "GET", "/x/info"); code == 200 {
						in.Add(1)
					}
				}
				if code, _ = g.as(qr, secret, device, "GET", "/x/info"); code != 403 {
					t.Error("QR 만으로 들어옴", code)
				}
			}()
		}
		all.Wait()
		if in.Load() != 1 {
			t.Fatal("들어온 기기", in.Load())
		}
	}
}

// QR 의 열쇠를 그대로 쓰던 판에서 이미 연결한 아이폰은 그대로 쓴다. 쓰지 않은 QR 은 버린다.
func TestOldKeys(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "keys.json"), []byte(`{"server":"abcd","keys":[{"id":"MB1","secret":"s1","name":"iPhone14,2","device":"d1","made":1,"seen":2,"way":"lan"},{"id":"MB2","secret":"s2","name":"","device":"","made":99999999999,"seen":0,"way":""}]}`), 0o600)
	k, err := openKeys(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := k.secret("MB1"); !ok || s != "s1" || k.server() != "abcd" || len(k.list()) != 1 {
		t.Error("연결한 아이폰이 없어짐", k.list())
	}
	if _, ok := k.secret("MB2"); ok {
		t.Error("쓰지 않은 옛 QR 이 살아 있음")
	}
}

// 같은 공유기 밖에서 바로 들어온 연결은 말을 듣기 전에 끊는다.
func TestIndoors(t *testing.T) {
	for at, want := range map[string]bool{"192.168.0.7:1": true, "10.1.2.3:1": true, "172.20.10.2:1": true, "127.0.0.1:1": true, "[::1]:1": true, "[fe80::1%12]:1": true, "[fd12::3]:1": true, "[::ffff:192.168.0.7]:1": true,
		"8.8.8.8:1": false, "172.32.0.1:1": false, "100.64.1.2:1": false, "[2001:db8::1]:1": false, "[::ffff:8.8.8.8]:1": false, "이상한 자리": false, "": false} {
		if nearby(at) != want {
			t.Error(at, !want)
		}
	}
	far, near := &fakeConn{at: "203.0.113.9:4000"}, &fakeConn{at: "192.168.0.7:4000"}
	c, err := indoors{&fakeDoor{[]net.Conn{far, near}}}.Accept()
	if err != nil || c != net.Conn(near) || !far.closed || near.closed {
		t.Error("밖에서 온 연결을 받음", c, err, far.closed)
	}
}

type fakeDoor struct{ come []net.Conn }

func (d *fakeDoor) Accept() (net.Conn, error) { c := d.come[0]; d.come = d.come[1:]; return c, nil }
func (d *fakeDoor) Close() error              { return nil }
func (d *fakeDoor) Addr() net.Addr            { return nil }

type fakeConn struct {
	net.Conn
	at     string
	closed bool
}

func (c *fakeConn) RemoteAddr() net.Addr { return place(c.at) }
func (c *fakeConn) Close() error         { c.closed = true; return nil }

type place string

func (p place) Network() string { return "tcp" }
func (p place) String() string  { return string(p) }
