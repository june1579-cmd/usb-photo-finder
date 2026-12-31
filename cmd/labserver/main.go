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
	"runtime"
	"runtime/pprof"
	"time"

	"movebox/internal/app"
)

// tick 은 프로그램이 멈추지 않고 돌고 있는지 남긴다.
func tick(file string) {
	f, err := os.Create(file)
	if err != nil {
		return
	}
	last := time.Now()
	for {
		time.Sleep(200 * time.Millisecond)
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		if now := time.Now(); now.Sub(last) > 700*time.Millisecond || now.Unix()%10 == 0 && now.Unix() != last.Unix() {
			fmt.Fprintf(f, "%s 사이 %.1f초 고루틴 %d 메모리 %dMB\n", now.Format("15:04:05.000"), now.Sub(last).Seconds(), runtime.NumGoroutine(), m.Sys>>20)
			_ = f.Sync()
		}
		last = time.Now()
	}
}

type desk struct{}

func (desk) PickFolder(string, string) string  { return "" }
func (desk) PickFiles(string, string) []string { return nil }
func (desk) Title(string)                      {}
func (desk) Attention()                        {}
func (desk) Tell(string, string) bool          { return true }
func (desk) Tray(bool)                         {}
func (desk) Paint(uint8, uint8, uint8)         {}

func main() {
	page := flag.String("page", "frontend", "")
	addr := flag.String("addr", ":9444", "")
	home := flag.String("home", `C:\lab`, "")
	flag.Parse()
	_ = os.MkdirAll(*home, 0o755)
	a := app.New(*home)
	a.Start(desk{})
	go tick(*home + `\tick.txt`)
	mux := http.NewServeMux()
	mux.HandleFunc("/stacks", func(w http.ResponseWriter, _ *http.Request) { _ = pprof.Lookup("goroutine").WriteTo(w, 2) })
	mux.Handle("/api/", a.Handler())
	mux.Handle("/thumb/", a.Handler())
	mux.HandleFunc("/log", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, *home+`\movebox_log.txt`) })
	mux.Handle("/disk/", http.StripPrefix("/disk/", http.FileServer(http.Dir(`C:\`))))
	mux.Handle("/", http.FileServer(http.Dir(*page)))
	fmt.Println("시험장 서버", *addr)
	log.Fatal(http.ListenAndServe(*addr, mux))
}
