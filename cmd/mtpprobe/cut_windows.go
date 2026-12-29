package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime/pprof"
	"sort"
	"sync/atomic"
	"time"

	"movebox/internal/wpd"
)

var began = time.Now()

func say(format string, args ...any) {
	fmt.Printf("%7.2f초 %s\n", time.Since(began).Seconds(), fmt.Sprintf(format, args...))
	_ = os.Stdout.Sync()
}

func hand(control, what string) {
	c := http.Client{Timeout: 5 * time.Second}
	r, err := c.Get(control + "/" + what)
	if err == nil {
		r.Body.Close()
	}
	say("조작 %s %v", what, err)
}

// cut 은 파일을 읽는 도중에 케이블을 뽑아, 읽기가 언제 어떤 오류로 돌아오는지 본다.
func cut(control string) {
	go func() { // 다른 일꾼들까지 멈추는지
		last := time.Now()
		for {
			time.Sleep(50 * time.Millisecond)
			if gap := time.Since(last); gap > 400*time.Millisecond {
				say("다른 고루틴이 %.1f초 멈췄음", gap.Seconds())
			}
			last = time.Now()
		}
	}()
	hand(control, "allow")
	hand(control, "plug")
	for _, way := range []string{"흐름 1MB", "흐름 256KB", "조각", "목록"} {
		var devices []wpd.Device
		for try := 0; try < 40 && len(devices) == 0; try++ {
			at := time.Now()
			err := wpd.Do(func() (err error) { devices, err = wpd.Devices(); return })
			if time.Since(at) > time.Second || err != nil {
				say("장치 찾기 %s %v", took(at), err)
			}
			if len(devices) == 0 {
				time.Sleep(500 * time.Millisecond)
			}
		}
		if len(devices) == 0 {
			say("장치가 돌아오지 않음")
			return
		}
		say("==== %s · 장치 %q", way, devices[0].Name)
		time.Sleep(3 * time.Second)
		var stage atomic.Value
		stage.Store("열기")
		done := make(chan struct{})
		go func() {
			defer close(done)
			err := wpd.Do(func() error { return pulled(devices[0], way, control, &stage) })
			say("일꾼 끝: %v", err)
		}()
		wait := func(d time.Duration) bool {
			select {
			case <-done:
				return true
			case <-time.After(d):
				return false
			}
		}
		if !wait(40 * time.Second) {
			say("40초가 지나도 끝나지 않음 (%v)", stage.Load())
			_ = pprof.Lookup("goroutine").WriteTo(os.Stdout, 2)
			hand(control, "plug")
			if !wait(40 * time.Second) {
				say("다시 꽂아도 끝나지 않음 (%v)", stage.Load())
				return
			}
		}
		at := time.Now()
		say("꽂힌 것 %d개 %s", len(wpd.Present()), took(at))
		hand(control, "plug")
		time.Sleep(4 * time.Second)
	}
}

func pulled(d wpd.Device, way, control string, stage *atomic.Value) error {
	s, err := wpd.Open(d.ID)
	if err != nil {
		return err
	}
	defer func() {
		stage.Store("장치 닫기")
		at := time.Now()
		s.Close()
		say("장치 닫기 %s", took(at))
	}()
	stage.Store("목록")
	stores, err := s.Storages()
	if err != nil || len(stores) == 0 {
		return fmt.Errorf("저장 공간 %d %v", len(stores), err)
	}
	var files []wpd.Object
	var folders []string
	var walk func(id string) error
	walk = func(id string) error {
		list, err := s.List(id)
		for _, o := range list {
			if o.Dir {
				folders = append(folders, o.ID)
				if err := walk(o.ID); err != nil {
					return err
				}
			} else {
				files = append(files, o)
			}
		}
		return err
	}
	for _, st := range stores {
		if err := walk(st.ID); err != nil {
			return err
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Size > files[j].Size })
	say("파일 %d개, 가장 큰 것 %d", len(files), files[0].Size)
	time.AfterFunc(700*time.Millisecond, func() { hand(control, "unplug") })
	var got int64
	report := func(what string, at time.Time, err error) {
		if gap := time.Since(at); gap > 300*time.Millisecond || err != nil {
			say("%s: %s 뒤에 돌아옴 %v (그때까지 %dMB)", what, took(at), err, got>>20)
		}
	}
	end := time.Now().Add(30 * time.Second)
	switch way {
	case "조각":
		p := make([]byte, 1<<20)
		for i := 0; time.Now().Before(end); i++ {
			stage.Store("조각 읽기")
			at := time.Now()
			n, err := s.Partial(files[0].ID, int64(i%20)<<20, p)
			got += int64(n)
			report("조각 읽기", at, err)
			if err != nil {
				break
			}
		}
	case "목록":
		for time.Now().Before(end) {
			stage.Store("목록 읽기")
			at := time.Now()
			_, err := s.List(folders[0])
			report("목록 읽기", at, err)
			if err != nil {
				break
			}
		}
	default:
		step := 1 << 20
		if way == "흐름 256KB" {
			step = 256 << 10
		}
		buf := make([]byte, step)
		for i := 0; time.Now().Before(end); i++ {
			stage.Store("파일 열기")
			at := time.Now()
			st, err := s.Stream(files[i%4].ID)
			report("파일 열기", at, err)
			if err != nil {
				break
			}
			for err == nil {
				stage.Store("읽기")
				at = time.Now()
				var n int
				n, err = st.Read(buf)
				got += int64(n)
				if err != io.EOF {
					report("읽기", at, err)
				}
			}
			stage.Store("파일 닫기")
			at = time.Now()
			st.Close()
			report("파일 닫기", at, nil)
			if err != io.EOF {
				break
			}
		}
	}
	for _, what := range []string{"다음 파일 열기", "저장 공간 묻기"} { // 끊긴 뒤에 하는 일들이 어떤 오류로 돌아오는지
		stage.Store(what)
		at := time.Now()
		if what == "다음 파일 열기" {
			_, err = s.Stream(files[1].ID)
		} else {
			_, err = s.Storages()
		}
		say("끊긴 뒤 %s: %s %v", what, took(at), err)
	}
	return nil
}
