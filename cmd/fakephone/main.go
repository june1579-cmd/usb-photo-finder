// 가짜 아이폰을 혼자 켠다. 진짜 프로그램이나 다른 도구를 붙여 시험할 때 쓴다.
//
//	go run ./cmd/fakephone -media <폴더> [-album 300] [-rate 60] [-app 2026.12.31.27 -left 48h]
package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"movebox/internal/fakephone"
)

func main() {
	media := flag.String("media", "media", "아이폰의 Media 폴더 노릇을 할 자리")
	album := flag.Int("album", 0, "폴더가 비어 있으면 사진 몇 장으로 채울지")
	rate := flag.Int64("rate", 0, "케이블 속도(MB/s)")
	addr := flag.String("addr", "127.0.0.1:27015", "")
	control := flag.String("control", "", "케이블을 빼고 꽂는 창구 주소")
	files := flag.Int("backup", 0, "전체 백업에 담을 파일 수")
	version := flag.String("app", "", "들어 있는 무브박스 앱의 판(2026.12.31.27)")
	left := flag.Duration("left", 7*24*time.Hour, "그 앱이 열리는 기한까지 남은 시간")
	ipa := flag.String("ipa", "", "이 자리에 -app 판의 시험용 앱 파일을 만들고 끝낸다")
	flag.Parse()
	if *ipa != "" {
		if err := fakephone.MakeIPA(*ipa, *version); err != nil {
			log.Fatal(err)
		}
		return
	}
	if _, err := os.Stat(*media); err != nil && *album > 0 {
		if err = fakephone.Build(*media, fakephone.Album(*album, 9), true); err != nil {
			log.Fatal(err)
		}
	}
	p, err := fakephone.Start(*media, *addr)
	if err != nil {
		log.Fatal(err)
	}
	p.Set(func(p *fakephone.Phone) { p.Rate, p.Backup.Files = *rate<<20, *files })
	p.Install(*version, *left, "cert-1")
	fmt.Println("가짜 아이폰:", p.Address())
	if *control == "" {
		select {}
	}
	http.HandleFunc("/unplug", func(http.ResponseWriter, *http.Request) { p.Unplug() })
	http.HandleFunc("/plug", func(http.ResponseWriter, *http.Request) { p.Set(func(p *fakephone.Phone) { p.Plugged = true }) })
	http.HandleFunc("/app", p.Door)
	log.Fatal(http.ListenAndServe(*control, nil))
}
