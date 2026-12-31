package shelf

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/unicode/norm"
)

func fill(t testing.TB, root string, files map[string]int, day func(int) time.Time) {
	t.Helper()
	i := 0
	names := []string{}
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		p := filepath.Join(root, filepath.FromSlash(n))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, files[n]), 0o644); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, day(i), day(i))
		i++
	}
}

func names(p Page) (out []string) {
	for _, f := range p.Folders {
		out = append(out, f.Path+"/")
	}
	for _, i := range p.Items {
		out = append(out, i.Path)
	}
	return out
}

func TestShelf(t *testing.T) {
	root := t.TempDir()
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	fill(t, root, map[string]int{
		"아이폰 사진/2026-12/20261201_090000_IMG_2.HEIC":  300,
		"아이폰 사진/2026-12/20261201_090000_IMG_10.MOV":  9000,
		"아이폰 사진/.movebox/ledger.txt":                 1,
		"무브박스/파일/계약서.pdf":                            50,
		"무브박스/.movebox/log/x":                        1,
		"아이폰 백업/0000/ab/abcdef":                      77,
		"자료/노래.mp3":                                  40,
		"자료/깊은/곳/영상 2.mp4":                           700,
		"자료/깊은/곳/영상 10.mp4":                          600,
		"$RECYCLE.BIN/x.jpg":                         5,
		"System Volume Information/tracking.log":     5,
		"맨위.zip":                                     20,
		"Thumbs.db":                                  5,
		"자료/" + norm.NFD.String("맥에서 온 사진") + ".jpg": 60,
	}, func(i int) time.Time { return base.Add(time.Duration(i) * time.Hour) })
	_ = os.Symlink("/etc", filepath.Join(root, "바깥"))
	s := Open(root, []string{"아이폰 사진", "갤럭시 사진"}, []string{`아이폰 백업`})
	defer s.Close()
	if !s.Wait(5 * time.Second) {
		t.Fatal("살피지 못함")
	}
	see := func(q Query, want ...string) Page {
		t.Helper()
		if q.Most == 0 {
			q.Most = 100
		}
		p := s.Ask(q)
		if got := names(p); !slices.Equal(got, want) {
			t.Errorf("%+v\n 나온 것 %q\n 바란 것 %q", q, got, want)
		}
		return p
	}
	mac := "자료/" + norm.NFD.String("맥에서 온 사진") + ".jpg"
	p := see(Query{Sort: "size"}, "아이폰 사진/2026-12/20261201_090000_IMG_10.MOV", "자료/깊은/곳/영상 2.mp4", "자료/깊은/곳/영상 10.mp4", "아이폰 사진/2026-12/20261201_090000_IMG_2.HEIC", mac, "무브박스/파일/계약서.pdf", "자료/노래.mp3", "맨위.zip")
	if p.Total != 8 || p.Bytes != 300+9000+50+40+700+600+20+60 || p.Counts[Photo] != 2 || p.Counts[Video] != 3 || p.Counts[Doc] != 1 || p.Counts[Audio] != 1 || p.Counts[Etc] != 1 {
		t.Error(p.Total, p.Bytes, p.Counts)
	}
	p = see(Query{Kind: Video, Sort: "name", Up: true}, "아이폰 사진/2026-12/20261201_090000_IMG_10.MOV", "자료/깊은/곳/영상 2.mp4", "자료/깊은/곳/영상 10.mp4")
	if p.Total != 3 || p.Counts[Photo] != 2 { // 종류를 골라도 다른 종류의 수는 그대로 보인다
		t.Error(p.Total, p.Counts)
	}
	see(Query{Where: "moved", Sort: "name", Up: true}, "아이폰 사진/2026-12/20261201_090000_IMG_2.HEIC", "아이폰 사진/2026-12/20261201_090000_IMG_10.MOV")
	see(Query{Where: "rest", Kind: Photo}, mac)
	see(Query{Find: "맥에서"}, mac)
	see(Query{Find: "MOV"}, "아이폰 사진/2026-12/20261201_090000_IMG_10.MOV")
	p = see(Query{Tree: true, Sort: "name", Up: true}, "무브박스/", "아이폰 사진/", "자료/", "맨위.zip")
	if p.Folders[2].Count != 4 || p.Folders[2].Size != 40+700+600+60 || p.Total != 1 || p.Own != 20 || p.Bytes != 300+9000+50+40+700+600+20+60 {
		t.Error(p.Folders)
	}
	see(Query{Tree: true, Dir: "자료", Sort: "name", Up: true}, "자료/깊은/", "자료/노래.mp3", mac)
	see(Query{Tree: true, Dir: "자료/깊은", Sort: "size"}, "자료/깊은/곳/")
	see(Query{Dir: "자료/깊은", Sort: "size"}, "자료/깊은/곳/영상 2.mp4", "자료/깊은/곳/영상 10.mp4")
	see(Query{Sort: "size", From: 6, Most: 1}, "자료/노래.mp3")
	see(Query{Sort: "size", From: 60, Most: 1})
	p = s.Ask(Query{Most: 1})
	if want := "자료/노래.mp3"; p.Items[0].Path != want && !strings.HasPrefix(p.Items[0].Path, "자료/") {
		t.Error(p.Items[0], want)
	}

	for _, ok := range []string{"맨위.zip", "자료/깊은/곳/영상 2.mp4", "자료/맥에서 온 사진.jpg", "아이폰 사진/2026-12/20261201_090000_img_2.heic"} {
		full, found := s.Find(ok)
		if _, err := os.Stat(full); !found || err != nil {
			t.Error("열지 못함", ok, full, err)
		}
	}
	for _, bad := range []string{"", "/", "..", "../x", "자료/../맨위.zip", "아이폰 사진/.movebox/ledger.txt", "아이폰 백업/0000/ab/abcdef", "바깥/passwd", "Thumbs.db", `자료\..\..\x`, "/etc/passwd", "C:/Windows/win.ini", "자료"} {
		if full, found := s.Find(bad); found {
			t.Error("열어 줌", bad, full)
		}
	}

	v := s.Ask(Query{Most: 1}).V
	fill(t, root, map[string]int{"새 폴더/새 파일.txt": 5}, func(int) time.Time { return base })
	again := func() {
		s.Touch()
		s.mu.Lock()
		s.walked = time.Time{}
		s.mu.Unlock()
		s.Wait(5 * time.Second)
	}
	again()
	if p = s.Ask(Query{Most: 1}); p.V == v || p.Total != 9 {
		t.Error("새 파일이 보이지 않음", p.Total)
	}
	v = p.V
	again()
	if s.Ask(Query{Most: 1}).V != v {
		t.Error("바뀐 것이 없는데 판이 달라짐")
	}
	gone := Open(filepath.Join(root, "없는 드라이브"), nil, nil)
	defer gone.Close()
	gone.Wait(300 * time.Millisecond)
	if p := gone.Ask(Query{}); !p.Gone || p.Total != 0 {
		t.Error("없는 드라이브", p)
	}
}

func TestNatural(t *testing.T) {
	want := []string{"1.jpg", "02.jpg", "2.jpg", "10.jpg", "img_1.jpg", "IMG_2.jpg", "IMG_02 (2).jpg", "IMG_10.jpg", "가 9", "가 10", "나"}
	for i := range want {
		for j := range want {
			c := Natural(want[i], want[j])
			if (c < 0) != (i < j) || (c > 0) != (i > j) {
				if !(want[i] == "02.jpg" || want[j] == "02.jpg" || strings.Contains(want[i]+want[j], "(2)")) {
					t.Error(want[i], want[j], c)
				}
			}
			if c != -Natural(want[j], want[i]) {
				t.Error("앞뒤가 다름", want[i], want[j])
			}
		}
	}
}

// 파일 20만 개짜리 드라이브에서도 바로 대답한다.
func TestShelfBig(t *testing.T) {
	s := Open(t.TempDir(), nil, nil)
	defer s.Close()
	dirs, spans, list := []string{""}, [][2]int32{{}}, []line{}
	for d := range 2000 {
		dirs = append(dirs, fmt.Sprintf("폴더 %d/안쪽 %d", d/50, d))
		first := int32(len(list))
		for f := range 100 {
			n := fmt.Sprintf("IMG_%04d.%s", (d*7+f*13)%9000, []string{"HEIC", "MOV", "pdf", "mp3", "bin"}[f%5])
			list = append(list, line{int32(d + 1), kindOf(n), n, int64(f * d), int64(1.7e9) + int64(f*d%5000)})
		}
		spans = append(spans, [2]int32{first, int32(len(list))})
	}
	s.mu.Lock()
	s.take(dirs, spans, list)
	s.ready, s.walked = true, time.Now().Add(time.Hour)
	s.mu.Unlock()
	for _, q := range []Query{{}, {Sort: "name"}, {Sort: "kind", Up: true}, {Tree: true}, {Find: "77", Sort: "size"}} {
		q.Most = 300
		began := time.Now()
		p := s.Ask(q)
		first := time.Since(began)
		began = time.Now()
		q.From = 5000
		s.Ask(q)
		t.Logf("%+v: %d개, 처음 %v, 다음 토막 %v", q, p.Total, first, time.Since(began))
		if first > 3*time.Second {
			t.Error("너무 느림", first)
		}
	}
	began := time.Now()
	for i := range 1000 {
		if _, ok := s.Find(s.path(int32(i * 199))); !ok {
			t.Fatal(i)
		}
	}
	t.Log("찾기 1000번", time.Since(began))
}
