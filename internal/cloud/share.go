package cloud

import (
	"archive/zip"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"movebox/internal/library"
	"movebox/internal/preview"
)

// 공유 링크: 주소를 아는 사람은 누구나, 정한 날까지 볼 수 있다. 주소는 짐작할 수 없는 22글자다.

// Share 는 공유 링크 하나다.
type Share struct {
	Token string      `json:"token"`
	Title string      `json:"title"`
	Items []ShareItem `json:"items"`
	Made  int64       `json:"made"`
	Until int64       `json:"until"`
	Seen  int         `json:"seen"` // 열어 본 횟수
}

// ShareItem 은 공유한 파일 하나다.
type ShareItem struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type shares struct {
	mu   sync.Mutex
	name string
	all  []Share
	work chan struct{} // 사진 바꾸기는 한 번에 하나씩
	kept map[string][]byte
}

func openShares(home string) *shares {
	s := &shares{name: in(home, "shares.json"), work: make(chan struct{}, 1), kept: map[string][]byte{}}
	if b, err := os.ReadFile(s.name); err == nil {
		_ = json.Unmarshal(b, &s.all)
	}
	return s
}

func (s *shares) write() error {
	b, err := json.Marshal(s.all)
	if err != nil {
		return err
	}
	return writeWhole(s.name, b)
}

func (s *shares) add(title string, items []ShareItem, days int) (Share, error) {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	now := time.Now()
	sh := Share{Token: base64.RawURLEncoding.EncodeToString(raw), Title: title, Items: items, Made: now.Unix(), Until: now.AddDate(0, 0, days).Unix()}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.all = slices.DeleteFunc(s.all, func(x Share) bool { return x.Until < now.Unix() })
	s.all = append(s.all, sh)
	return sh, s.write()
}

func (s *shares) list() []Share {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix()
	out := []Share{}
	for _, x := range s.all {
		if x.Until >= now {
			out = append(out, x)
		}
	}
	return out
}

func (s *shares) drop(token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.all = slices.DeleteFunc(s.all, func(x Share) bool { return x.Token == token })
	return s.write()
}

func (s *shares) find(token string, count bool) (Share, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.all {
		if s.all[i].Token == token && s.all[i].Until >= time.Now().Unix() {
			if count {
				s.all[i].Seen++
				_ = s.write()
			}
			return s.all[i], true
		}
	}
	return Share{}, false
}

var sharePage = template.Must(template.New("share").Parse(`<!doctype html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex">
<title>{{.Title}}</title>
<style nonce="{{.Nonce}}">
:root{color-scheme:light dark;--page:#fff;--ink:#0f2a2d;--dim:#516a6c;--panel:#f1f6f5;--line:#d3dfdd;--main:#00685f}
@media (prefers-color-scheme:dark){:root{--page:#0d2023;--ink:#e6f1f0;--dim:#9db7b7;--panel:#142c2f;--line:#2a4649;--main:#0b7a70}}
*{box-sizing:border-box;margin:0}body{background:var(--page);color:var(--ink);font:400 16px/1.5 -apple-system,"Apple SD Gothic Neo","Malgun Gothic",sans-serif;word-break:keep-all;padding-bottom:96px}
header{padding:28px 20px 18px;max-width:1080px;margin:0 auto}h1{font-size:24px;line-height:1.3;letter-spacing:-.01em}header p{color:var(--dim);margin-top:4px}
.pics{display:grid;grid-template-columns:repeat(auto-fill,minmax(110px,1fr));gap:3px;max-width:1080px;margin:0 auto}
.pics a{position:relative;aspect-ratio:1;background:var(--panel);overflow:hidden}.pics img{width:100%;height:100%;object-fit:cover;display:block}
.pics span{position:absolute;left:6px;bottom:5px;font-size:12px;font-weight:600;color:#fff;background:rgba(4,30,33,.72);padding:0 5px;border-radius:3px}
ul{list-style:none;padding:0 20px;max-width:1080px;margin:12px auto 0}li a{display:flex;gap:12px;justify-content:space-between;padding:13px 0;border-bottom:1px solid var(--line);color:inherit;text-decoration:none}
li small{color:var(--dim);white-space:nowrap}li b{font-weight:600;overflow-wrap:anywhere}
footer{position:fixed;inset:auto 0 0;padding:12px 20px calc(12px + env(safe-area-inset-bottom));background:var(--page);border-top:1px solid var(--line);text-align:center}
.main{display:inline-block;width:min(420px,100%);padding:13px 24px;border-radius:9px;background:var(--main);color:#fff;font-weight:700;text-decoration:none}
</style></head><body>
<header><h1>{{.Title}}</h1><p>{{.Note}}</p></header>
{{if .Pics}}<div class="pics">{{range .Pics}}<a href="{{.View}}"><img src="{{.Tile}}" alt="{{.Name}}" loading="lazy">{{if .Mark}}<span>{{.Mark}}</span>{{end}}</a>{{end}}</div>{{end}}
{{if .Files}}<ul>{{range .Files}}<li><a href="{{.Down}}"><b>{{.Name}}</b><small>{{.Size}}</small></a></li>{{end}}</ul>{{end}}
<footer><a class="main" href="{{.All}}">{{.AllText}}</a></footer>
</body></html>`))

func (s *Server) share(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/s/"), "/")
	h := w.Header()
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Robots-Tag", "noindex")
	ko := s.host.Lang() != "en"
	say := func(k, e string) string {
		if ko {
			return k
		}
		return e
	}
	sh, ok := s.shares.find(parts[0], len(parts) == 1 && r.Method == http.MethodGet)
	if !ok || r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprintln(w, say("링크의 기한이 지났거나 공유가 끝났습니다.", "This link has expired or is no longer shared."))
		return
	}
	if len(parts) == 1 {
		s.sharePage(w, sh, say)
		return
	}
	if parts[1] == "zip" {
		s.shareAll(w, r, sh)
		return
	}
	n := -1
	if len(parts) == 3 {
		n, _ = strconv.Atoi(parts[2])
	}
	if n < 0 || n >= len(sh.Items) {
		http.NotFound(w, r)
		return
	}
	it := sh.Items[n]
	f, st, err := s.open(it.Key)
	if err != nil {
		http.Error(w, say("지금은 열 수 없습니다. 드라이브가 연결되어 있지 않을 수 있습니다.", "This can't be opened right now."), http.StatusServiceUnavailable)
		return
	}
	defer f.Close()
	h.Set("Cache-Control", "private, max-age=3600")
	switch parts[1] {
	case "t":
		b, err := preview.Tile(it.Name, f, st.Size())
		if err != nil {
			http.NotFound(w, r)
			return
		}
		h.Set("Content-Type", "image/jpeg")
		_, _ = w.Write(b)
	case "v":
		if contentType(it.Name) == "image/heic" { // 아이폰이 아니면 HEIC 를 볼 수 없는 기기가 많다
			if b := s.shares.jpeg(it, f, st.Size()); b != nil {
				h.Set("Content-Type", "image/jpeg")
				h.Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": strings.TrimSuffix(it.Name, path.Ext(it.Name)) + ".jpg"}))
				_, _ = w.Write(b)
				return
			}
		}
		h.Set("Content-Type", contentType(it.Name))
		h.Set("Content-Security-Policy", "sandbox")
		http.ServeContent(w, r, "", st.ModTime(), f)
	default:
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": it.Name}))
		http.ServeContent(w, r, "", st.ModTime(), f)
	}
}

// jpeg 은 HEIC 를 JPEG 으로 바꾼다. 바꾸는 데 몇 초가 걸리므로 최근 것은 기억해 둔다.
func (s *shares) jpeg(it ShareItem, f io.ReaderAt, size int64) []byte {
	s.work <- struct{}{}
	defer func() { <-s.work }()
	s.mu.Lock()
	b := s.kept[it.Key]
	s.mu.Unlock()
	if b != nil {
		return b
	}
	b, err := preview.JPEG(it.Name, f, size)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	if len(s.kept) > 40 {
		clear(s.kept)
	}
	s.kept[it.Key] = b
	s.mu.Unlock()
	return b
}

func (s *Server) sharePage(w http.ResponseWriter, sh Share, say func(k, e string) string) {
	type card struct{ View, Tile, Down, Name, Mark, Size string }
	base := "/s/" + sh.Token
	var pics, files []card
	var total int64
	for i, it := range sh.Items {
		n := itoa(i)
		total += it.Size
		c := card{View: base + "/v/" + n, Tile: base + "/t/" + n, Down: base + "/d/" + n, Name: it.Name, Size: human(it.Size)}
		if library.IsMedia(it.Name) && !library.IsRaw(it.Name) {
			if library.IsVideo(it.Name) {
				c.Mark = say("동영상", "Video")
			}
			pics = append(pics, c)
		} else {
			files = append(files, c)
		}
	}
	title := sh.Title
	if title == "" {
		title = say("공유한 파일", "Shared files")
	}
	until := time.Unix(sh.Until, 0)
	note := fmt.Sprintf(say("%d개 · %s · %d월 %d일까지 볼 수 있습니다", "%d items · %s · available until %d/%d"), len(sh.Items), human(total), until.Month(), until.Day())
	nonce := random(12)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'nonce-"+nonce+"'; base-uri 'none'; frame-ancestors 'none'")
	_ = sharePage.Execute(w, map[string]any{"Lang": say("ko", "en"), "Nonce": nonce, "Title": title, "Note": note, "Pics": pics, "Files": files, "All": base + "/zip",
		"AllText": say("모두 받기", "Download all")})
}

func (s *Server) shareAll(w http.ResponseWriter, r *http.Request, sh Share) {
	name := sh.Title
	if name == "" {
		name = "MoveBox"
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".zip"}))
	if r.Method == http.MethodHead {
		return
	}
	z := zip.NewWriter(w)
	defer z.Close()
	used := map[string]bool{}
	for i, it := range sh.Items {
		f, st, err := s.open(it.Key)
		if err != nil {
			continue
		}
		n := it.Name
		if used[strings.ToLower(n)] {
			n = itoa(i+1) + "_" + n
		}
		used[strings.ToLower(n)] = true
		head := &zip.FileHeader{Name: n, Method: zip.Store, Modified: st.ModTime()}
		to, err := z.CreateHeader(head)
		if err == nil {
			_, err = io.Copy(to, f)
		}
		f.Close()
		if err != nil {
			return
		}
	}
}

func human(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	v, i := float64(n), 0
	for v >= 1000 && i < len(units)-1 {
		v, i = v/1000, i+1
	}
	if i == 0 || v >= 100 {
		return fmt.Sprintf("%.0f%s", v, units[i])
	}
	return fmt.Sprintf("%.1f%s", v, units[i])
}
