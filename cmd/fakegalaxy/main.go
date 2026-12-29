// 가상 갤럭시를 켜고 QEMU 가 꽂아 가기를 기다린다.
//
//	fakegalaxy -root <폴더> [-addr :4000] [-slow]
package main

import (
	"flag"
	"log"
	"net"

	"movebox/internal/fakegalaxy"
)

func main() {
	root := flag.String("root", "phone", "바로 아래 폴더 하나하나가 저장 공간이 되는 폴더")
	addr := flag.String("addr", ":4000", "")
	slow := flag.Bool("slow", false, "한꺼번에 묻는 명령을 모르는 휴대폰")
	flag.Parse()
	g, err := fakegalaxy.New(*root)
	if err != nil {
		log.Fatal(err)
	}
	g.Slow = *slow
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Println("가상 갤럭시:", l.Addr())
	log.Fatal(g.Serve(l))
}
