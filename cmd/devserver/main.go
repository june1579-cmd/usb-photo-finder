//go:build !windows

// 화면을 만들고 시험할 때 쓰는 서버. 가짜 휴대폰과 가짜 드라이브를 붙여 브라우저에서 프로그램 전체를 돌려 본다.
//
//	go run ./cmd/devserver -count 700 -rate 60 [-phone galaxy] → http://127.0.0.1:8080
package main

import (
	"bytes"
	"flag"
	"fmt"
	"image/jpeg"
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
	"movebox/internal/signer"
	"movebox/internal/wpd"
)

type desk struct {
	pick  string
	files []string
}

func (d desk) PickFolder(string, string) string  { return d.pick }
func (d desk) PickFiles(string, string) []string { return d.files }
func (d desk) Title(string)                      {}
func (d desk) Attention()                        {}
func (d desk) Tell(head, text string) bool       { log.Println("알림:", head, "/", text); return true }
func (d desk) Paint(r, g, b uint8)               {}
func (d desk) Tray(bool)                         {}

func main() {
	count := flag.Int("count", 700, "사진 수")
	rate := flag.Int64("rate", 60, "케이블 속도(MB/s)")
	addr := flag.String("addr", "127.0.0.1:8080", "")
	work := flag.String("work", "", "작업 폴더")
	months := flag.Int("months", 22, "")
	start := flag.String("start", "", "처음 상태: noservice, trust, allow, nodrive")
	which := flag.String("phone", "iphone", "꽂혀 있는 휴대폰: iphone, galaxy, both, none")
	odd := flag.Int("odd", 0, "케이블로 지울 수 없는 편집한 동영상의 수. 받은 사진과 PC 에 보이지 않는 사진도 함께 넣는다")
	version := flag.String("ios", "", "아이폰의 iOS 판")
	has := flag.String("app", "", "아이폰에 든 무브박스 앱의 판(2026.12.31.27)")
	left := flag.Duration("left", 7*24*time.Hour, "그 앱이 열리는 기한까지 남은 시간")
	helper := flag.String("signer", "", "앱의 사용 허가를 받아 오는 도우미. 시험할 때는 cmd/fakesigner 를 만들어 넣는다")
	flag.Parse()
	if *work == "" {
		*work, _ = os.MkdirTemp("", "movebox-dev")
	}
	page, _ := filepath.Abs("frontend")
	if err := os.Chdir(*work); err != nil { // 드라이브 이름이 D: 처럼 보이게 작업 폴더 안에 그런 이름의 폴더를 만든다
		log.Fatal(err)
	}
	*work, _ = os.Getwd()
	os.Setenv("XDG_CACHE_HOME", filepath.Join(*work, "cache")) // 연결한 아이폰의 열쇠도 작업 폴더 안에 둔다
	media := filepath.Join(*work, "media")
	shots := fakephone.Album(*count, *months)
	if *odd > 0 {
		shots = append(shots, fakephone.Odd(shots[0].Taken.Add(26*time.Hour), *odd)...)
	}
	if _, err := os.Stat(media); err != nil {
		if err = fakephone.Build(media, shots, true); err != nil {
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
	fill("D:")
	internal := []drive.Drive{drives[0], drives[1]}
	drive.Fake = drives
	phone, err := fakephone.Start(media, "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	phone.Set(func(p *fakephone.Phone) {
		if p.Rate = *rate << 20; *version != "" {
			p.Version = *version
		}
	})
	phone.Install(*has, *left, "cert-1")
	os.Setenv("USBMUXD_SOCKET_ADDRESS", phone.Address())
	signer.Program = *helper
	switch *start {
	case "noservice":
		os.Setenv("USBMUXD_SOCKET_ADDRESS", "127.0.0.1:1")
	case "trust":
		phone.Set(func(p *fakephone.Phone) { p.Trusted = false })
	case "nodrive":
		drive.Fake = internal
	}
	seen := &fakephone.Explorer{Root: media, Shots: shots, Ask: true}
	wpd.Fake = slowly{seen}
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
	a.Start(desk{pick: filepath.Join("D:", "가족", "휴대폰"), files: []string{filepath.Join("D:", "문서", "강습 계약서.pdf"), filepath.Join("D:", "여행", "제주 2025", "바다 03.jpg")}})
	mux := http.NewServeMux()
	mux.Handle("/api/", a.Handler())
	mux.Handle("/thumb/", a.Handler())
	mux.Handle("/", http.FileServer(http.Dir(page)))
	mux.HandleFunc("/dev/app", phone.Door)
	mux.HandleFunc("/dev/", func(w http.ResponseWriter, r *http.Request) { // 시험용 조작
		switch strings.TrimPrefix(r.URL.Path, "/dev/") {
		case "unplug":
			phone.Unplug()
		case "plug":
			seen.Replug()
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
			seen.Refuse = strings.HasSuffix(r.URL.Path, "refuse")
		}
		fmt.Fprintln(w, "ok")
	})
	fmt.Println("http://"+*addr, *work)
	log.Fatal(http.ListenAndServe(*addr, mux))
}

// slowly 는 진짜처럼 하나씩 시간을 들여 지운다.
type slowly struct{ *fakephone.Explorer }

func (s slowly) Delete(ids []string) []error {
	time.Sleep(4 * time.Millisecond)
	return s.Explorer.Delete(ids)
}

// fill 은 외장하드에 전부터 있던 파일들을 만든다.
func fill(root string) {
	if _, err := os.Stat(filepath.Join(root, "문서")); err == nil {
		return
	}
	at := time.Date(2025, 8, 3, 14, 20, 0, 0, time.Local)
	put := func(name string, data []byte, days int) {
		p := filepath.Join(root, filepath.FromSlash(name))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, data, 0o644)
		when := at.AddDate(0, 0, days)
		_ = os.Chtimes(p, when, when)
	}
	for i := range 46 {
		var b bytes.Buffer
		_ = jpeg.Encode(&b, fakephone.Scene(i*13+5, i%9 == 8), &jpeg.Options{Quality: 80})
		put(fmt.Sprintf("여행/제주 2025/바다 %02d.jpg", i+1), b.Bytes(), i/6)
	}
	for i, n := range []string{"문서/강습 계약서.pdf", "문서/2025년 매출.xlsx", "문서/2024년 매출.xlsx", "문서/안내문 초안.hwp", "문서/사업 계획/발표 자료.pptx", "문서/사업 계획/회의 기록 1.txt", "문서/사업 계획/회의 기록 2.txt", "문서/사업 계획/회의 기록 10.txt",
		"음악/파도 소리.mp3", "음악/연습/기타 녹음.m4a", "프로그램/설치 파일.exe", "프로그램/자료 모음.zip", "아주 긴 이름을 가진 파일이 있을 때 화면에서 어떻게 보이는지 확인하려고 만든 파일입니다 (최종) (진짜 최종).docx"} {
		put(n, bytes.Repeat([]byte("x"), 1500*(i*i*37+3)), i*9)
	}
	put("영상/드론 촬영.mp4", bytes.Repeat([]byte("v"), 48<<20), 30)
}
