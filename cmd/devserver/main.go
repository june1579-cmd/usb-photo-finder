//go:build !windows

// 화면을 만들고 시험할 때 쓰는 서버. 가짜 휴대폰과 가짜 드라이브를 붙여 브라우저에서 프로그램 전체를 돌려 본다.
//
//	go run ./cmd/devserver -count 700 -rate 60 [-phone galaxy] → http://127.0.0.1:8080
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"movebox/internal/app"
	"movebox/internal/drive"
	"movebox/internal/fakegalaxy"
	"movebox/internal/fakephone"
	"movebox/internal/wpd"
)

type desk struct{ pick string }

func (d desk) PickFolder(string, string) string { return d.pick }
func (d desk) Title(string)                     {}
func (d desk) Attention()                       {}
func (d desk) Paint(r, g, b uint8)              {}

func main() {
	count := flag.Int("count", 700, "사진 수")
	rate := flag.Int64("rate", 60, "케이블 속도(MB/s)")
	addr := flag.String("addr", "127.0.0.1:8080", "")
	work := flag.String("work", "", "작업 폴더")
	months := flag.Int("months", 22, "")
	start := flag.String("start", "", "처음 상태: noservice, trust, allow, nodrive")
	which := flag.String("phone", "iphone", "꽂혀 있는 휴대폰: iphone, galaxy, both, none")
	flag.Parse()
	if *work == "" {
		*work, _ = os.MkdirTemp("", "movebox-dev")
	}
	page, _ := filepath.Abs("frontend")
	if err := os.Chdir(*work); err != nil { // 드라이브 이름이 D: 처럼 보이게 작업 폴더 안에 그런 이름의 폴더를 만든다
		log.Fatal(err)
	}
	*work, _ = os.Getwd()
	media := filepath.Join(*work, "media")
	if _, err := os.Stat(media); err != nil {
		if err = fakephone.Build(media, fakephone.Album(*count, *months), true); err != nil {
			log.Fatal(err)
		}
	}
	drives := []drive.Drive{
		{Root: "C:", Label: "", FS: "NTFS", Total: 500e9, Free: 120e9, System: true, Serial: "11112222"},
		{Root: "E:", Label: "데이터", FS: "NTFS", Total: 2000e9, Free: 900e9, Serial: "33334444"},
		{Root: "D:", Label: "내 외장하드", FS: "NTFS", Total: 1000e9, Free: 512e9, External: true, Serial: "1234ABCD"},
		{Root: "F:", Label: "SAMSUNG", FS: "exFAT", Total: 256e9, Free: 3e9, External: true, Stick: true, Serial: "99998888"},
		{Root: "Z:", Label: "photos", FS: "NTFS", Total: 8000e9, Free: 5000e9, Network: true, Serial: "N1"},
	}
	for _, d := range drives {
		os.MkdirAll(d.Root, 0o755)
	}
	internal := []drive.Drive{drives[0], drives[1]}
	drive.Fake = drives
	phone, err := fakephone.Start(media, "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	phone.Set(func(p *fakephone.Phone) { p.Rate = *rate << 20 })
	os.Setenv("USBMUXD_SOCKET_ADDRESS", phone.Address())
	switch *start {
	case "noservice":
		os.Setenv("USBMUXD_SOCKET_ADDRESS", "127.0.0.1:1")
	case "trust":
		phone.Set(func(p *fakephone.Phone) { p.Trusted = false })
	case "nodrive":
		drive.Fake = internal
	}
	wpd.Fake = &windowsView{root: media}
	if *which == "galaxy" || *which == "none" {
		phone.Set(func(p *fakephone.Phone) { p.Plugged = false })
	}
	inner := filepath.Join(*work, "galaxy")
	if _, err := os.Stat(inner); err != nil {
		if err = fakegalaxy.Fill(inner, *count, *months); err != nil {
			log.Fatal(err)
		}
	}
	g, err := fakegalaxy.New(inner)
	if err != nil {
		log.Fatal(err)
	}
	g.Rate = *rate << 20
	galaxy := fakegalaxy.NewSession(g)
	galaxy.Plug(*which == "galaxy" || *which == "both")
	galaxy.Allow(*start != "allow")
	wpd.Handsets = []wpd.Handset{galaxy}

	a := app.New(*work)
	a.Start(desk{pick: filepath.Join("D:", "가족", "휴대폰")})
	mux := http.NewServeMux()
	mux.Handle("/api/", a.Handler())
	mux.Handle("/thumb/", a.Handler())
	mux.Handle("/", http.FileServer(http.Dir(page)))
	mux.HandleFunc("/dev/", func(w http.ResponseWriter, r *http.Request) { // 시험용 조작
		switch strings.TrimPrefix(r.URL.Path, "/dev/") {
		case "unplug":
			phone.Unplug()
		case "plug":
			phone.Set(func(p *fakephone.Phone) { p.Plugged = true })
		case "untrust":
			phone.Set(func(p *fakephone.Phone) { p.Trusted = false })
		case "trust":
			phone.Set(func(p *fakephone.Phone) { p.Trusted = true })
		case "gunplug":
			galaxy.Plug(false)
		case "gplug":
			galaxy.Plug(true)
		case "gdeny", "gallow":
			galaxy.Allow(strings.HasSuffix(r.URL.Path, "gallow"))
		case "grefuse", "gobey":
			galaxy.Refuse(strings.HasSuffix(r.URL.Path, "grefuse"))
		case "nodrive":
			drive.Fake = internal
		case "drive":
			drive.Fake = drives
		case "refuse", "allow":
			wpd.Fake.(*windowsView).refuse = strings.HasSuffix(r.URL.Path, "refuse")
		}
		fmt.Fprintln(w, "ok")
	})
	fmt.Println("http://"+*addr, *work)
	log.Fatal(http.ListenAndServe(*addr, mux))
}

// windowsView 는 Windows 탐색기에 보이는 아이폰의 모습을 흉내 낸다.
type windowsView struct {
	root   string
	refuse bool
	ids    map[string]string
}

func (v *windowsView) Walk(each func(wpd.Object)) {
	v.ids = map[string]string{}
	n := 0
	filepath.Walk(filepath.Join(v.root, "DCIM"), func(p string, st os.FileInfo, err error) error {
		if err == nil && !st.IsDir() {
			n++
			id := fmt.Sprintf("o%X", n)
			v.ids[id] = p
			at := st.ModTime().Add(9 * time.Hour).UTC()
			each(wpd.Object{ID: id, Folder: at.Format("200601") + "__", Name: st.Name(), Size: st.Size(), Created: at, CanDelete: true})
		}
		return nil
	})
}

func (v *windowsView) Delete(ids []string) []error {
	time.Sleep(4 * time.Millisecond)
	out := make([]error, len(ids))
	for i, id := range ids {
		if v.refuse {
			out[i] = wpd.AccessDenied
		} else {
			os.Remove(v.ids[id])
		}
	}
	return out
}
