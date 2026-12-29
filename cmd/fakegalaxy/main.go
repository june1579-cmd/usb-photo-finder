// 가상 갤럭시를 켜고 QEMU 가 꽂아 가기를 기다린다.
//
//	fakegalaxy -root <폴더> [-fill 300] [-addr :4000] [-control :4001] [-deny] [-slow]
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"

	"movebox/internal/fakegalaxy"
)

func main() {
	root := flag.String("root", "phone", "바로 아래 폴더 하나하나가 저장 공간이 되는 폴더")
	fill := flag.Int("fill", 0, "폴더가 비어 있으면 사진 몇 장으로 채울지")
	addr := flag.String("addr", ":4000", "")
	control := flag.String("control", "", "케이블을 빼고 꽂고 '허용'을 누르는 창구")
	deny := flag.Bool("deny", false, "'허용'을 누르지 않은 채 시작")
	slow := flag.Bool("slow", false, "한꺼번에 묻는 명령을 모르는 휴대폰")
	flag.Parse()
	if _, err := os.Stat(*root); err != nil && *fill > 0 {
		if err = fakegalaxy.Fill(*root, *fill, 6); err != nil {
			log.Fatal(err)
		}
	}
	g, err := fakegalaxy.New(*root)
	if err != nil {
		log.Fatal(err)
	}
	g.Slow, g.Allowed = *slow, !*deny
	if *control != "" {
		for name, f := range map[string]func(){"allow": func() { g.Permit(true) }, "deny": func() { g.Permit(false) }, "unplug": func() { g.Cable(false) }, "plug": func() { g.Cable(true) }} {
			http.HandleFunc("/"+name, func(w http.ResponseWriter, _ *http.Request) { log.Print("조작: ", name); f(); fmt.Fprintln(w, "ok") })
		}
		go func() { log.Fatal(http.ListenAndServe(*control, nil)) }()
	}
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Println("가상 갤럭시:", l.Addr())
	log.Fatal(g.Serve(l))
}
