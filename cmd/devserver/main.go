//go:build !windows

// 화면을 만들고 시험할 때 쓰는 서버. 가짜 아이폰과 가짜 외장하드를 붙여 브라우저에서 프로그램 전체를 돌려 본다.
//
//	go run ./cmd/devserver -count 700 -rate 60 → http://127.0.0.1:8080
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
	"movebox/internal/fakephone"
	"movebox/internal/wpd"
)

type desk struct{ pick string }

func (d desk) PickFolder(string, string) string { return d.pick }
func (d desk) Title(string)                     {}
func (d desk) Attention()                       {}

func main() {
	count := flag.Int("count", 700, "사진 수")
	rate := flag.Int64("rate", 60, "케이블 속도(MB/s)")
	addr := flag.String("addr", "127.0.0.1:8080", "")
	work := flag.String("work", "", "작업 폴더")
	months := flag.Int("months", 22, "")
	start := flag.String("start", "", "처음 상태: noservice, nophone, trust, locked, nodrive")
	flag.Parse()
	if *work == "" {
		*work, _ = os.MkdirTemp("", "movebox-dev")
	}
	media, disk := filepath.Join(*work, "media"), filepath.Join(*work, "외장하드")
	if _, err := os.Stat(media); err != nil {
		if err = fakephone.Build(media, fakephone.Album(*count, *months), true); err != nil {
			log.Fatal(err)
		}
	}
	os.MkdirAll(disk, 0o755)
	drives := []drive.Drive{
		{Root: disk, Label: "내 외장하드", FS: "NTFS", Total: 1000e9, Free: 512e9, External: true, Serial: "1234ABCD"},
		{Root: *work, Label: "SAMSUNG", FS: "exFAT", Total: 256e9, Free: 3e9, External: true, Serial: "99998888"},
	}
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
	case "nophone":
		phone.Set(func(p *fakephone.Phone) { p.Plugged = false })
	case "trust":
		phone.Set(func(p *fakephone.Phone) { p.Trusted = false })
	case "nodrive":
		drive.Fake = nil
	}
	wpd.Fake = &windowsView{root: media}

	a := app.New(*work)
	a.Start(desk{pick: filepath.Join(disk, "가족", "휴대폰")})
	mux := http.NewServeMux()
	mux.Handle("/api/", a.Handler())
	mux.Handle("/thumb/", a.Handler())
	mux.Handle("/", http.FileServer(http.Dir("frontend")))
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
		case "nodrive":
			drive.Fake = nil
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
