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
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gen2brain/h265/heic"
)

type testHost struct {
	total, free atomic.Int64
	asked       []BackupAsk
	t           *testing.T
}

func (h *testHost) Name() string          { return "PC" }
func (h *testHost) Lang() string          { return "ko" }
func (h *testHost) Version() string       { return "1" }
func (h *testHost) Paired(string)         {}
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
	k, err := s.keys.offer()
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
	again.id, again.pass = again.s.keys.ring.Keys[0].ID, again.s.keys.ring.Keys[0].Secret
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
	time.Sleep(50 * time.Millisecond)
	filepath.WalkDir(g.dir, func(p string, d fs.DirEntry, err error) error {
		if strings.HasSuffix(p, ".movebox-part") || strings.HasSuffix(p, ".bin") {
			t.Error("찌꺼기가 남음", p)
		}
		return nil
	})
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
	for _, bad := range []string{"files/", "photos/", ".movebox/", "photos/2026-12/"} {
		if code, _, _ := g.ask("POST", "/x/drop", []byte(`{"prefix":"`+bad+`"}`), nil); code/100 == 2 {
			t.Error("지우면 안 되는 자리를 지움", bad)
		}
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

// QR 은 한 대만, 10분 안에만 쓸 수 있다.
func TestPairing(t *testing.T) {
	g := start(t, t.TempDir())
	link, err := g.s.Link()
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(link)
	raw, _ := base64.RawURLEncoding.DecodeString(u.Query().Get("d"))
	var l struct{ K, S, F string }
	json.Unmarshal(raw, &l)
	if code, _, _ := g.ask("GET", "/x/info", nil, nil); code != 403 {
		t.Error("새 QR 을 만들었는데 앞의 것이 살아 있음", code)
	}
	g.id, g.pass = l.K, l.S
	g.must("GET", "/x/info", nil, map[string]string{"X-Movebox-Device": "abc", "X-Movebox-Name": url.QueryEscape("태준의 아이폰")})
	keys := g.s.Keys()
	if i := slices.IndexFunc(keys, func(k Key) bool { return k.ID == l.K }); i < 0 || keys[i].Name != "태준의 아이폰" || keys[i].Secret != "" {
		t.Fatalf("%+v", keys)
	}
	g.s.keys.ring.Keys[0].Made -= 3600
	g.must("GET", "/x/info", nil, nil) // 이미 연결한 아이폰은 기한이 없다
	g.s.Forget(l.K)
	if code, _, _ := g.ask("GET", "/x/info", nil, nil); code != 403 {
		t.Error("끊은 아이폰이 들어옴", code)
	}
}
