//go:build windows

// 시험장(QEMU 안의 진짜 Windows)에서 쓰는 서버. 화면 창만 없고 나머지는 진짜 프로그램과 같다. 바깥의 브라우저로 접속해 눌러 본다.
//
//	labserver -page C:\frontend -addr :9444
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"

	"movebox/internal/app"
)

type desk struct{}

func (desk) PickFolder(string, string) string { return "" }
func (desk) Title(string)                     {}
func (desk) Attention()                       {}
func (desk) Paint(uint8, uint8, uint8)        {}

func main() {
	page := flag.String("page", "frontend", "")
	addr := flag.String("addr", ":9444", "")
	home := flag.String("home", `C:\lab`, "")
	flag.Parse()
	_ = os.MkdirAll(*home, 0o755)
	a := app.New(*home)
	a.Start(desk{})
	mux := http.NewServeMux()
	mux.Handle("/api/", a.Handler())
	mux.Handle("/thumb/", a.Handler())
	mux.HandleFunc("/log", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, *home+`\movebox_log.txt`) })
	mux.Handle("/disk/", http.StripPrefix("/disk/", http.FileServer(http.Dir(`C:\`))))
	mux.Handle("/", http.FileServer(http.Dir(*page)))
	fmt.Println("시험장 서버", *addr)
	log.Fatal(http.ListenAndServe(*addr, mux))
}
