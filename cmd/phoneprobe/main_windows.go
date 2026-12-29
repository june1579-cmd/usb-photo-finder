// phoneprobe 는 아이폰이 Windows 에 보여 주는 목록을 파일에 적는다. 아무것도 지우거나 바꾸지 않는다.
// 아이폰이 꽂혀 있지 않으면 꽂을 때까지 기다리고, 뺐다가 다시 꽂으면 한 번 더 적는다.
package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"

	"movebox/internal/apple"
	"movebox/internal/library"
	"movebox/internal/wpd"
)

const patience = 6 * time.Hour // 이만큼 기다려도 꽂지 않으면 스스로 닫는다

func main() {
	_ = windows.SetConsoleOutputCP(65001)
	self, _ := os.Executable()
	dir := filepath.Dir(self)
	fmt.Println("무브박스 확인 도구 - 읽기만 합니다. 아무것도 지우지 않습니다.")
	fmt.Println("아이폰을 케이블로 꽂고 잠금을 풀어 주세요. 꽂으면 저절로 시작합니다.")
	begin, last, n := time.Now(), "", 0
	for n < 4 && time.Since(begin) < patience {
		list, _ := apple.Devices()
		now := ""
		if len(list) > 0 {
			now = list[0].UDID
		}
		if now == "" && last != "" {
			fmt.Println("아이폰이 빠졌습니다. 다시 꽂으면 한 번 더 읽습니다.")
		}
		if now == "" || now == last {
			last = now
			time.Sleep(time.Second)
			continue
		}
		if !ready(list[0]) {
			time.Sleep(2 * time.Second)
			continue
		}
		last = now
		n++
		name := "MoveBox-check.txt"
		if n > 1 {
			name = fmt.Sprintf("MoveBox-check%d.txt", n)
		}
		if err := write(filepath.Join(dir, name)); err != nil {
			fmt.Println("파일을 만들 수 없습니다:", err)
			time.Sleep(20 * time.Second)
			return
		}
		fmt.Println("다 됐습니다. 이 창을 닫으셔도 됩니다.")
	}
}

// ready 는 잠금이 풀려 사진 목록을 볼 수 있을 때까지 기다린다.
func ready(d apple.Device) bool {
	p, err := apple.Open(d)
	if err != nil {
		return false
	}
	a, err := p.Files(10 * time.Second)
	if err != nil {
		return false
	}
	a.Close()
	for i := 0; i < 90; i++ { // Windows 에 목록이 보이기까지 조금 걸린다
		n := 0
		_ = wpd.Do(func() error {
			ids, err := wpd.Phones()
			if err != nil || len(ids) == 0 {
				return err
			}
			s, err := wpd.Open(ids[0])
			if err != nil {
				return err
			}
			defer s.Close()
			n = s.Rooms()
			return nil
		})
		if n > 0 {
			return true
		}
		if list, _ := apple.Devices(); len(list) == 0 {
			return false
		}
		time.Sleep(2 * time.Second)
	}
	return true
}

func write(name string) error {
	f, err := os.Create(name + ".tmp")
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 1<<20)
	fmt.Println("아이폰의 목록을 읽고 있습니다. 1분쯤 걸릴 수 있습니다.")
	began := time.Now()
	fmt.Fprintln(w, "MoveBox-check", began.Format(time.DateTime))
	run(w)
	fmt.Fprintf(w, "\n끝 %.1f초\n", time.Since(began).Seconds())
	w.Flush()
	f.Close()
	return os.Rename(name+".tmp", name) // 다 적은 것만 제 이름으로 보인다
}

func run(w *bufio.Writer) {
	defer func() {
		if e := recover(); e != nil {
			fmt.Fprintln(w, "멈춤:", e)
		}
	}()
	list, err := apple.Devices()
	fmt.Fprintf(w, "Apple 창구 %d개 %v\n", len(list), err)
	for _, d := range list {
		p, err := apple.Open(d)
		if err != nil {
			fmt.Fprintln(w, "열지 못함", err)
			continue
		}
		fmt.Fprintln(w, p.Model, p.Version)
		total, free, all, err := p.Usage()
		fmt.Fprintln(w, "저장 공간", total, free, all, err)
		a, err := p.Files(20 * time.Second)
		if err != nil {
			fmt.Fprintln(w, "파일 창구", err)
			continue
		}
		if err = library.Dump(a, os.TempDir(), w); err != nil {
			fmt.Fprintln(w, "목록", err)
		}
		look := func(dir string) {
			fmt.Fprintln(w, "####", dir)
			for _, n := range names(a, dir) {
				i, err := a.Stat(n)
				fmt.Fprintln(w, n, i.Size, i.BTime.Format("060102 150405"), i.MTime.Format("060102 150405"), err)
			}
		}
		for _, dir := range names(a, "/DCIM") { // 정말 있는 파일들
			look(dir)
		}
		for _, dir := range names(a, "/PhotoData/Mutations/DCIM") { // 편집한 결과와 편집 기록
			for _, one := range names(a, dir) {
				look(one + "/Adjustments")
			}
		}
		a.Close()
	}
	fmt.Println("사진 앱의 목록을 읽었습니다. 이제 Windows 에 보이는 목록을 읽습니다.")
	err = wpd.Do(func() error {
		ids, err := wpd.Phones()
		if err != nil || len(ids) == 0 {
			return fmt.Errorf("Windows 에 아이폰이 보이지 않음 %d %v", len(ids), err)
		}
		s, err := wpd.Open(ids[0])
		if err != nil {
			return err
		}
		defer s.Close()
		s.Dump(w)
		return nil
	})
	fmt.Fprintln(w, "Windows 쪽 끝", err)
}

func names(a *apple.AFC, dir string) (out []string) {
	list, err := a.Names(dir)
	if err != nil {
		return nil
	}
	for _, n := range list {
		if n != "." && n != ".." {
			out = append(out, dir+"/"+n)
		}
	}
	return out
}
