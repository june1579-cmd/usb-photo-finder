// 진짜 Windows 의 휴대폰 연결 기능이 어떻게 움직이는지 재어 본다. 시험장에서만 쓴다.
//
//	mtpprobe [-delete 이름] [-only 장치 이름의 일부]
package main

import (
	"bytes"
	"crypto/sha1"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"movebox/internal/wpd"
)

func main() {
	del := flag.String("delete", "", "이 이름의 파일을 지워 본다")
	pull := flag.String("cut", "", "읽는 도중에 케이블을 뽑아 본다. 가상 갤럭시의 조작 주소")
	guard := flag.String("watch", "", "이 프로그램이 멈추는지 지켜본다")
	flag.Parse()
	if *guard != "" {
		watch(*guard, flag.Arg(0), flag.Arg(1))
		return
	}
	if *pull != "" {
		cut(*pull)
		return
	}
	devices := []wpd.Device{}
	for try := 0; try < 60; try++ {
		err := wpd.Do(func() (err error) { devices, err = wpd.Devices(); return })
		if len(devices) > 0 {
			break
		}
		if try%10 == 0 {
			fmt.Println("장치를 기다림", err)
		}
		time.Sleep(2 * time.Second)
	}
	fmt.Printf("장치 %d개\n", len(devices))
	bad := len(devices) == 0
	for _, d := range devices {
		fmt.Printf("\n==== %q 제조사 %q 애플 %v\n     %s\n", d.Name, d.Maker, d.Apple, d.ID)
		if err := wpd.Do(func() error { return probe(d, *del) }); err != nil {
			fmt.Println("실패:", err)
			bad = true
		}
	}
	if bad {
		os.Exit(1)
	}
}

func took(at time.Time) string { return fmt.Sprintf("%.0fms", time.Since(at).Seconds()*1000) }

func probe(d wpd.Device, del string) error {
	at := time.Now()
	s, err := wpd.Open(d.ID)
	if err != nil {
		return err
	}
	defer s.Close()
	fmt.Println("열기", took(at))
	about, err := s.Details()
	fmt.Printf("정보 %+v %v\n", about, err)
	var stores []wpd.Storage
	for try := 0; try < 20; try++ {
		if stores, err = s.Storages(); len(stores) > 0 {
			break
		}
		time.Sleep(time.Second)
	}
	fmt.Printf("저장 공간 %+v %v\n", stores, err)
	type found struct {
		o    wpd.Object
		path string
	}
	var files []found
	var walk func(id, path string) error
	walk = func(id, path string) error {
		at := time.Now()
		list, err := s.List(id)
		fmt.Printf("목록 %-40s %5d개 %8s 하나씩 %v %v\n", path, len(list), took(at), s.Slow(), err)
		if err != nil {
			return err
		}
		for i, o := range list {
			if i < 2 || o.Size > 4<<30 {
				fmt.Printf("     %s %q %d %s 폴더 %v 지우기 %v\n", o.ID, o.Name, o.Size, o.Created.Format(time.DateTime), o.Dir, o.CanDelete)
			}
			if o.Dir {
				if err := walk(o.ID, path+"/"+o.Name); err != nil {
					return err
				}
			} else {
				files = append(files, found{o, path + "/" + o.Name})
			}
		}
		return nil
	}
	for _, st := range stores {
		if err := walk(st.ID, st.Name); err != nil {
			return err
		}
	}
	// 답 번호가 우리가 아는 모양인지
	for _, q := range []struct {
		name string
		code uint32
		args []uint32
	}{{"저장 공간 번호", 0x1004, nil}, {"맨 위의 이름들", 0x9805, []uint32{0, 0, 0xDC07, 0, 1}}, {"모르는 명령", 0x9999, nil}} {
		at := time.Now()
		b, err := s.MTP(q.code, q.args, 1<<20)
		fmt.Printf("MTP %04X %s: %d바이트 %v %s %x\n", q.code, q.name, len(b), err, took(at), b[:min(len(b), 40)])
	}
	sort.Slice(files, func(i, j int) bool { return files[i].o.Size < files[j].o.Size })
	read := func(id string, step int) ([]byte, int, error) {
		st, err := s.Stream(id)
		if err != nil {
			return nil, 0, err
		}
		defer st.Close()
		var out bytes.Buffer
		buf := make([]byte, step)
		calls := 0
		for {
			n, err := st.Read(buf)
			calls++
			out.Write(buf[:n])
			if err == io.EOF {
				return out.Bytes(), calls, nil
			}
			if err != nil {
				return out.Bytes(), calls, err
			}
		}
	}
	pick := map[int]bool{0: true, 1: true, len(files) / 2: true, len(files) - 1: true}
	for i, f := range files {
		if !pick[i] {
			continue
		}
		var whole []byte
		for _, step := range []int{1 << 20, 256 << 10, 4 << 20} {
			at := time.Now()
			b, calls, err := read(f.o.ID, step)
			sec := time.Since(at).Seconds()
			fmt.Printf("읽기 %-46s %11d 중 %11d %4d번 %6.0fms %6.1fMB/s sha1 %x %v\n", f.path, f.o.Size, len(b), calls, sec*1000, float64(len(b))/1e6/sec, sha1.Sum(b), err)
			whole = b
			if len(b) < 2<<20 {
				break
			}
		}
		if st, err := s.Stream(f.o.ID); err == nil {
			fmt.Printf("     권하는 크기 %d", st.Best)
			head := make([]byte, 100)
			n, e1 := st.Read(head)
			e2 := st.Jump(int64(len(whole) / 2))
			n2, e3 := st.Read(head)
			fmt.Printf(" · 앞 %d %v · 건너뛰기 %v · 뒤 %d %v 맞음 %v\n", n, e1, e2, n2, e3, n2 > 0 && bytes.Equal(head[:n2], whole[len(whole)/2:len(whole)/2+n2]))
			st.Close()
		}
		if len(whole) > 0 {
			for _, q := range [][2]int{{0, 65536}, {len(whole) / 3, 500}, {max(0, len(whole)-300000), 300000}} {
				p := make([]byte, min(q[1], len(whole)-q[0]))
				at := time.Now()
				n, err := s.Partial(f.o.ID, int64(q[0]), p)
				fmt.Printf("     자리 %d 부터 %d: %d %v %s 맞음 %v\n", q[0], len(p), n, err, took(at), bytes.Equal(p[:n], whole[q[0]:q[0]+n]))
			}
		}
		at := time.Now()
		b, err := s.Thumb(f.o.ID)
		fmt.Printf("     작은 사진 %d바이트 %v %s\n", len(b), err, took(at))
	}
	// 읽다 만 채 다른 파일을 열어도 되는지
	if len(files) > 2 {
		big, small := files[len(files)-1], files[0]
		st, err := s.Stream(big.o.ID)
		if err == nil {
			buf := make([]byte, 1<<20)
			_, e1 := st.Read(buf)
			at := time.Now()
			b, _, e2 := read(small.o.ID, 1<<20)
			_, e3 := st.Read(buf)
			fmt.Printf("겹쳐 열기: 큰 것 %v · 작은 것 %d/%d %v (%s) · 큰 것 이어서 %v\n", e1, len(b), small.o.Size, e2, took(at), e3)
			at = time.Now()
			st.Close()
			fmt.Println("읽다 만 것을 닫기", took(at))
		}
		b, _, err := read(small.o.ID, 1<<20)
		fmt.Printf("닫은 뒤 읽기 %d/%d %v\n", len(b), small.o.Size, err)
	}
	for _, f := range files {
		if del == "" || !strings.EqualFold(f.o.Name, del) {
			continue
		}
		at := time.Now()
		each, err := s.Delete([]string{f.o.ID})
		fmt.Printf("지우기 %s: %v %v %s\n", f.path, each, err, took(at))
		_, e := s.Stream(f.o.ID)
		fmt.Printf("지운 것 열기: %v\n", e)
	}
	return nil
}
