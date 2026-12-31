package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"movebox/internal/apple"
	"movebox/internal/fakephone"
	"movebox/internal/library"
	"movebox/internal/mover"
	"movebox/internal/shelf"
)

// 앱으로 보내다가 케이블로 옮기고, 케이블로 옮기다가 앱으로 보내도 잃어버리거나 두 벌이 되지 않는다.

func tree(t *testing.T, root string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".movebox" {
				return fs.SkipDir
			}
			return nil
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(root, p)
		out[filepath.ToSlash(rel)] = b
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func equal(t *testing.T, what string, got, want map[string][]byte) {
	t.Helper()
	for k, v := range want {
		if !bytes.Equal(got[k], v) {
			t.Errorf("%s: %s 이 없거나 다름 (%d, %d)", what, k, len(got[k]), len(v))
		}
	}
	for k := range got {
		if want[k] == nil {
			t.Errorf("%s: 바라지 않은 파일 %s", what, k)
		}
	}
}

type cable struct {
	fake  *fakephone.Phone
	phone *apple.Phone
	lib   *library.Library
}

func plug(t *testing.T, n int) cable {
	t.Helper()
	var shots []fakephone.Shot
	begin := time.Date(2026, 5, 27, 0, 0, 0, 0, time.UTC)
	for i := range n {
		s := fakephone.Shot{Dir: "100APPLE", Name: fmt.Sprintf("IMG_%04d.HEIC", i+1), Size: 40000 + i*137, Taken: begin.Add(time.Duration(i) * 70 * time.Hour), Zone: 9 * 3600}
		switch i % 6 {
		case 2:
			s.Name, s.Video, s.Seconds, s.Size = fmt.Sprintf("IMG_%04d.MOV", i+1), true, 9, 6<<20+i*1001
		case 4:
			s.Live = 1<<20 + i
		case 5:
			s.Edited = 30000 + i
		}
		shots = append(shots, s)
	}
	media := t.TempDir()
	if err := fakephone.Build(media, shots, true); err != nil {
		t.Fatal(err)
	}
	fake, err := fakephone.Start(media, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fake.Close)
	t.Setenv("USBMUXD_SOCKET_ADDRESS", fake.Address())
	d, err := apple.Devices()
	if err != nil || len(d) != 1 {
		t.Fatal(d, err)
	}
	p, err := apple.Open(d[0])
	if err != nil {
		t.Fatal(err)
	}
	lib, err := library.Read(func() (*apple.AFC, error) { return p.Files(5 * time.Second) }, t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return cable{fake, p, lib}
}

func (c cable) move(t *testing.T, root string, after int) mover.Result {
	t.Helper()
	ledger := mover.OpenLedger(root, fakephone.UDID)
	defer ledger.Close()
	m := mover.New(c.phone, ledger, mover.Options{Root: root, Log: func(string, ...any) {}})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m.OnProgress = func(p mover.Progress) { // after 퍼센트쯤 갔을 때 사용자가 멈춘다
		if after > 0 && p.Bytes*100 > p.Total*int64(after) {
			cancel()
		}
	}
	r, err := m.Run(ctx, c.lib.Items)
	if err != nil && (after == 0 || ctx.Err() == nil) {
		t.Fatal(err)
	}
	return r
}

func sorted(m map[string][]byte) (out []string) {
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// send 는 앱이 하듯이 사진 하나를 올린다.
func (g *rig) send(name string, body []byte) int {
	code, _, _ := g.ask("PUT", "/movebox/"+Photos+name, body, map[string]string{"If-None-Match": "*", "X-Movebox-Time": "1798600000000"})
	return code
}

func TestStopAndChange(t *testing.T) {
	c := plug(t, 24)
	model := filepath.Join(t.TempDir(), "본보기")
	c.move(t, model, 0)
	want := tree(t, model) // 케이블로 처음부터 끝까지 옮겼을 때의 모습
	names := sorted(want)
	if len(names) < 30 {
		t.Fatal(names)
	}
	begin := func(g *rig, name string, size int) string {
		out := g.must("POST", "/movebox/"+Photos+name+"?uploads=", nil, map[string]string{"If-None-Match": "*", "X-Movebox-Piece": fmt.Sprint(size)})
		var u struct{ UploadId string }
		if xml.Unmarshal(out, &u) != nil || u.UploadId == "" {
			t.Fatal(string(out))
		}
		return u.UploadId
	}

	t.Run("앱으로 보내다가 케이블로", func(t *testing.T) {
		dir := t.TempDir()
		g := start(t, dir)
		root := filepath.Join(dir, "아이폰 사진")
		video := names[slices.IndexFunc(names, func(n string) bool { return len(want[n]) > 5<<20 })]
		for i, n := range names {
			if i%2 == 0 && n != video {
				if code := g.send(n, want[n]); code != 200 {
					t.Fatal(n, code)
				}
			}
		}
		const piece = 2 << 20
		id := begin(g, video, piece) // 큰 동영상은 첫 조각만 가고
		tags := []string{}
		part := func(n int) {
			t.Helper()
			code, _, h := g.ask("PUT", fmt.Sprintf("/movebox/%s%s?partNumber=%d&uploadId=%s", Photos, video, n, id), want[video][(n-1)*piece:min(n*piece, len(want[video]))], nil)
			if code != 200 {
				t.Fatal("조각", n, code)
			}
			tags = append(tags, h.Get("ETag"))
		}
		part(1)
		cut := names[1] // 사진 하나는 가다가 끊겼다
		r, _ := http.NewRequest("PUT", g.web.URL+"/movebox/"+escape(Photos+cut, false), io.MultiReader(bytes.NewReader(want[cut][:9000]), broken{}))
		r.ContentLength = int64(len(want[cut]))
		r.Header.Set("If-None-Match", "*")
		Sign(r, g.id, g.pass, "UNSIGNED-PAYLOAD", time.Now())
		if res, err := http.DefaultClient.Do(r); err == nil {
			res.Body.Close()
		}
		g.s.Hold(true)
		got := c.move(t, root, 0)
		g.s.Hold(false)
		if got.Already < 5 || len(got.Failures) > 0 {
			t.Error("이미 있는 것을 알아보지 못함", got.Already, got.Failures)
		}
		equal(t, "케이블로 마저 옮긴 뒤", tree(t, root), want)

		// 앱이 하던 것을 이어서 해도 두 벌이 되지 않는다
		for n := 2; (n-1)*piece < len(want[video]); n++ {
			part(n)
		}
		var done strings.Builder
		done.WriteString("<CompleteMultipartUpload>")
		for i, tag := range tags {
			fmt.Fprintf(&done, "<Part><PartNumber>%d</PartNumber><ETag>%s</ETag></Part>", i+1, tag)
		}
		done.WriteString("</CompleteMultipartUpload>")
		if code, out, _ := g.ask("POST", "/movebox/"+Photos+video+"?uploadId="+id, []byte(done.String()), nil); code != 412 {
			t.Error("이미 있는 동영상을 덮어씀", code, string(out))
		}
		if left, _ := os.ReadDir(filepath.Join(root, ".movebox", "in")); len(left) != 0 {
			t.Error("받다 만 것이 남음", left)
		}
		for _, n := range names {
			if code := g.send(n, want[n]); code != 412 {
				t.Error(n, code)
			}
		}
		equal(t, "앱이 이어서 한 뒤", tree(t, root), want)
		if r := c.move(t, root, 0); r.Items != 0 || r.Already != len(c.lib.Items) {
			t.Error("다시 옮기면 모두 이미 있어야 함", r.Items, r.Already)
		}
	})

	t.Run("케이블로 옮기다가 앱으로", func(t *testing.T) {
		dir := t.TempDir()
		g := start(t, dir)
		root := filepath.Join(dir, "아이폰 사진")
		g.s.Hold(true)
		if code, out, _ := g.ask("PUT", "/movebox/"+Photos+names[0], want[names[0]], map[string]string{"If-None-Match": "*"}); code != 503 || !bytes.Contains(out, []byte("SlowDown")) {
			t.Error("옮기는 동안에는 앱을 기다리게 해야 함", code, string(out))
		}
		if code, _, _ := g.ask("PUT", "/movebox/"+Files+"메모.txt", []byte("x"), nil); code != 200 { // 다른 자리는 괜찮다
			t.Error(code)
		}
		var info struct{ Moving bool }
		_ = json.Unmarshal(g.must("GET", "/x/info", nil, nil), &info)
		if !info.Moving {
			t.Error("옮기는 중이라고 알리지 않음")
		}
		c.fake.Set(func(p *fakephone.Phone) { p.Rate = 6 << 20 }) // 케이블이 너무 빠르면 멈추기 전에 끝난다
		c.move(t, root, 40)
		c.fake.Set(func(p *fakephone.Phone) { p.Rate = 0 })
		g.s.Hold(false)
		half := tree(t, root)
		if len(half) < 4 || len(half) == len(want) {
			t.Fatal("중간에 멈추지 않음", len(half), len(want))
		}
		fresh := 0
		for _, n := range names {
			switch code := g.send(n, want[n]); {
			case code == 412 && half[n] != nil:
			case code == 200 && half[n] == nil:
				fresh++
			default:
				t.Error(n, code, half[n] != nil)
			}
		}
		if fresh != len(want)-len(half) {
			t.Error(fresh)
		}
		equal(t, "앱으로 마저 보낸 뒤", tree(t, root), want)
		if r := c.move(t, root, 0); r.Items != 0 || r.Already != len(c.lib.Items) {
			t.Error("다시 옮기면 모두 이미 있어야 함", r.Items, r.Already)
		}
		equal(t, "한 번 더 옮긴 뒤", tree(t, root), want)
	})
}

type broken struct{}

func (broken) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

// 드라이브의 모든 파일을 보고 가져가되, 밖으로 나가거나 바꾸지는 못한다.
func TestDriveView(t *testing.T) {
	dir := t.TempDir()
	g := start(t, dir)
	put := func(name string, b []byte) {
		p := filepath.Join(dir, filepath.FromSlash(name))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	doc := noise(5000)
	put("자료/2025년 #1 견적 100%.pdf", doc)
	put("자료/그림.png", nil)
	f, _ := os.Create(filepath.Join(dir, "자료", "그림.png"))
	pngOf(t, f, 640, 480)
	put("아이폰 사진/2026-12/20261201_090000_IMG_0001.JPG", noise(300))
	if code, _, _ := g.ask("GET", "/x/drive?most=10", nil, nil); code != 503 {
		t.Error("드라이브가 정해지지 않았는데", code)
	}
	x := shelf.Open(dir, []string{"아이폰 사진"}, []string{"home", "무브박스"})
	defer x.Close()
	g.s.Shelve(x, shelf.NewPictures(t.TempDir()))
	x.Wait(5 * time.Second)
	var p shelf.Page
	if err := json.Unmarshal(g.must("GET", "/x/drive?sort=size&most=10", nil, nil), &p); err != nil || p.Total != 3 || p.Counts["photo"] != 2 || p.Counts["doc"] != 1 {
		t.Fatal(err, p)
	}
	_ = json.Unmarshal(g.must("GET", "/x/drive?where=rest&kind=doc&find="+url.QueryEscape("견적")+"&most=10", nil, nil), &p)
	if len(p.Items) != 1 || p.Items[0].Path != "자료/2025년 #1 견적 100%.pdf" {
		t.Fatal(p.Items)
	}
	if b := g.must("GET", "/movebox/"+Drive+p.Items[0].Path, nil, nil); !bytes.Equal(b, doc) {
		t.Error("내용이 다름")
	}
	if code, b, _ := g.ask("GET", "/movebox/"+Drive+p.Items[0].Path, nil, map[string]string{"Range": "bytes=10-19"}); code != 206 || !bytes.Equal(b, doc[10:20]) {
		t.Error(code, len(b))
	}
	for range 2 { // 두 번째는 모아 둔 것
		if b := g.must("GET", "/x/thumb?key="+url.QueryEscape("drive/자료/그림.png"), nil, nil); len(b) < 500 || b[0] != 0xFF {
			t.Error("작은 사진이 아님", len(b))
		}
	}
	if code, _, _ := g.ask("GET", "/x/thumb?key="+url.QueryEscape("drive/자료/2025년 #1 견적 100%.pdf"), nil, nil); code != 404 {
		t.Error(code)
	}
	for _, bad := range []string{"../home/keys.json", "home/keys.json", "무브박스/.movebox/store.json", "자료", "자료/", "없는 것.txt", "자료/../home/keys.json"} {
		if code, _, _ := g.ask("GET", "/movebox/"+Drive+bad, nil, nil); code == 200 {
			t.Error("열어 줌", bad)
		}
	}
	for _, m := range []struct{ method, path string }{{"PUT", "/movebox/drive/자료/새것.txt"}, {"DELETE", "/movebox/drive/자료/그림.png"}, {"PUT", "/movebox/drive/자료/그림.png"}} {
		g.ask(m.method, m.path, []byte("x"), nil)
	}
	g.ask("PUT", "/movebox/drive/자료/그림.png", nil, map[string]string{"X-Amz-Copy-Source": "/movebox/files/x"})
	g.ask("POST", "/x/move", []byte(`{"From":"drive/자료/그림.png","To":"files/그림.png"}`), nil)
	g.ask("POST", "/x/drop", []byte(`{"Prefix":"drive/자료/"}`), nil)
	g.ask("POST", "/movebox?delete=", []byte(`<Delete><Object><Key>drive/자료/그림.png</Key></Object></Delete>`), nil)
	g.ask("POST", "/x/share", []byte(`{"Title":"x","Items":[{"Key":"drive/자료/그림.png"}],"Days":1}`), nil)
	if st, err := os.Stat(filepath.Join(dir, "자료", "그림.png")); err != nil || st.Size() < 100 {
		t.Error("바뀌거나 지워짐", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "자료", "새것.txt")); err == nil {
		t.Error("새 파일이 생김")
	}
	res, err := http.Get(g.web.URL + "/movebox/drive/" + url.PathEscape("자료") + "/x")
	if err != nil || res.StatusCode != 403 {
		t.Error("열쇠 없이", res.StatusCode, err)
	}
}

// PC 에서 고른 것을 아이폰이 받아 간다.
func TestSendToPhone(t *testing.T) {
	dir := t.TempDir()
	g := start(t, dir)
	pc := t.TempDir()
	want := map[string][]byte{"여행/IMG_1.HEIC": noise(4000), "여행/IMG_1.MOV": noise(90000), "여행/IMG_2.jpg": noise(3000), "여행/IMG_3.mp4": noise(50000), "여행/안/계약서.pdf": noise(700), "여행/.숨김": noise(5), "여행/Thumbs.db": noise(5)}
	for n, b := range want {
		p := filepath.Join(pc, filepath.FromSlash(n))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, b, 0o644)
	}
	me := map[string]string{"X-Movebox-Device": "시험 기기"}
	if n, err := g.s.Send("시험 기기", []string{filepath.Join(pc, "여행"), filepath.Join(pc, "여행", "IMG_2.jpg")}); n != 5 || err != nil {
		t.Fatal(n, err)
	}
	if n, _ := g.s.Send("시험 기기", []string{filepath.Join(pc, "여행", "IMG_2.jpg")}); n != 0 {
		t.Error("같은 것이 두 번 줄에 섬", n)
	}
	if _, err := g.s.Send("시험 기기", []string{filepath.Join(pc, "없음")}); err == nil {
		t.Error("없는 파일")
	}
	read := func(head map[string]string) (out []Gift) {
		if err := json.Unmarshal(g.must("GET", "/x/inbox", nil, head), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if n := len(read(map[string]string{"X-Movebox-Device": "남의 기기"})); n != 0 {
		t.Error("다른 아이폰에 보임", n)
	}
	list := read(me)
	if len(list) != 5 {
		t.Fatal(list)
	}
	pairs := map[string]int{}
	for _, x := range list {
		b := g.must("GET", "/movebox/"+Inbox+x.ID, nil, nil)
		i := slices.IndexFunc(sorted(want), func(n string) bool { return strings.HasSuffix(n, "/"+x.Name) })
		if n := sorted(want)[i]; !bytes.Equal(b, want[n]) || int64(len(b)) != x.Size {
			t.Error("내용이 다름", n)
		}
		if x.Group != "" {
			pairs[x.Group]++
		}
		if kind := map[string]string{".HEIC": "photo", ".jpg": "photo", ".MOV": "video", ".mp4": "video", ".pdf": "file"}[filepath.Ext(x.Name)]; x.Kind != kind {
			t.Error(x.Name, x.Kind)
		}
	}
	if len(pairs) != 1 || pairs[list[slices.IndexFunc(list, func(x Gift) bool { return x.Name == "IMG_1.HEIC" })].Group] != 2 {
		t.Error("라이브 포토의 짝", pairs)
	}
	s := g.s.Sending()
	if s == nil || s.All != 5 || s.Done != 0 || s.Got != s.Bytes || !s.Going {
		t.Error(s)
	}
	news := func() (out struct {
		Inbox  int
		Moving bool
	}) {
		_ = json.Unmarshal(g.must("GET", "/x/news", nil, me), &out)
		return out
	}
	if x := news(); x.Inbox != 5 || x.Moving {
		t.Errorf("소식 %+v", x)
	}
	g.s.Hold(true)
	if !news().Moving {
		t.Error("옮기는 중이라고 알리지 않음")
	}
	g.s.Hold(false)
	// 껐다 켜도 줄은 남는다
	if again := openOutbox(filepath.Join(dir, "home")); len(again.list) != 5 {
		t.Error(len(again.list))
	}
	body, _ := json.Marshal(map[string]any{"done": []string{list[0].ID, list[1].ID, list[2].ID}, "failed": map[string]string{list[3].ID: "photos"}})
	g.must("POST", "/x/inbox", body, me)
	if code, _, _ := g.ask("GET", "/movebox/"+Inbox+list[0].ID, nil, nil); code != 404 {
		t.Error("다 받은 것을 또 줌", code)
	}
	last := g.s.outbox.list[slices.IndexFunc(g.s.outbox.list, func(x *sending) bool { return x.State == "" })]
	_ = os.Remove(last.Path) // 보내기 전에 지워졌다
	if n := len(read(me)); n != 0 {
		t.Error(n)
	}
	if s = g.s.Sending(); s.Done != 3 || s.Failed != 2 || s.Going || !slices.Contains(s.Why, "gone") || !slices.Contains(s.Why, "photos") {
		t.Errorf("%+v", s)
	}
	if n, _ := g.s.Send("시험 기기", []string{filepath.Join(pc, "여행", "IMG_2.jpg")}); n != 1 || g.s.Sending().All != 1 { // 다 끝난 뒤에는 새로 센다
		t.Error(n, g.s.Sending())
	}
	g.s.Unsend()
	if g.s.Sending() != nil || len(read(me)) != 0 {
		t.Error("그만둔 뒤에도 남음")
	}
	if code, _, _ := g.ask("PUT", "/movebox/"+Inbox+"x", []byte("x"), nil); code == 200 {
		t.Error("받는 자리에 적음")
	}
}

func pngOf(t *testing.T, f *os.File, w, h int) {
	t.Helper()
	defer f.Close()
	if err := png.Encode(f, picture(w, h, 3)); err != nil {
		t.Fatal(err)
	}
}
