package main

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// thread 는 Windows 가 알려 주는 스레드 하나의 모습이다(SYSTEM_THREAD_INFORMATION).
type thread struct {
	Kernel, User, Created int64
	Waited                uint32
	Start                 uintptr
	Process, ID           uintptr
	Priority, Base        int32
	Switches              uint32
	State, Reason         uint32
}

func find(name string) (pid uint32, threads []thread, private, handles uintptr) {
	buf := make([]byte, 4<<20)
	var n uint32
	if err := windows.NtQuerySystemInformation(windows.SystemProcessInformation, unsafe.Pointer(&buf[0]), uint32(len(buf)), &n); err != nil {
		say("프로세스 목록 %v", err)
		return
	}
	for at := uint32(0); ; {
		p := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&buf[at]))
		if strings.EqualFold(p.ImageName.String(), name) {
			first := unsafe.Pointer(uintptr(unsafe.Pointer(p)) + unsafe.Sizeof(*p))
			return uint32(p.UniqueProcessID), append(threads, unsafe.Slice((*thread)(first), p.NumberOfThreads)...), p.PrivatePageCount, uintptr(p.HandleCount)
		}
		if p.NextEntryOffset == 0 {
			return
		}
		at += p.NextEntryOffset
	}
}

// watch 는 name 이 답하지 않게 되면 그때의 모습을 통째로 남긴다.
func watch(name, url, out string) {
	c := http.Client{Timeout: 4 * time.Second}
	bad, dumps := 0, 0
	for i := 0; ; i++ {
		time.Sleep(500 * time.Millisecond)
		at := time.Now()
		r, err := c.Get(url)
		if err == nil {
			r.Body.Close()
		}
		if gap := time.Since(at); err != nil || gap > time.Second {
			say("%s 답 %s %v", time.Now().Format("15:04:05"), took(at), err)
			bad++
		} else {
			if bad > 0 {
				say("%s 다시 답함", time.Now().Format("15:04:05"))
			}
			bad = 0
		}
		at = time.Now()
		if f, err := os.Create(`C:\watch.tmp`); err == nil {
			_, _ = f.Write(make([]byte, 4096))
			_ = f.Sync()
			f.Close()
		}
		if gap := time.Since(at); gap > time.Second {
			say("%s 디스크에 적는 데 %s", time.Now().Format("15:04:05"), took(at))
		}
		if bad != 2 && bad != 12 || dumps == 2 {
			continue
		}
		dumps++
		pid, threads, private, handles := find(name)
		say("프로세스 %d · 스레드 %d · 메모리 %dMB · 핸들 %d", pid, len(threads), private>>20, handles)
		time.Sleep(time.Second)
		_, later, _, _ := find(name)
		for _, t := range threads {
			busy := int64(0)
			for _, l := range later {
				if l.ID == t.ID {
					busy = l.Kernel + l.User - t.Kernel - t.User
				}
			}
			fmt.Printf("      스레드 %5d 상태 %d 까닭 %d · 1초 동안 일한 시간 %dms · 커널 %dms 사용자 %dms · 시작 %x\n", t.ID, t.State, t.Reason, busy/1e4, t.Kernel/1e4, t.User/1e4, t.Start)
		}
		say("덤프 %v", dump(pid, fmt.Sprintf(`%s\hang%d.dmp`, out, dumps)))
	}
}

func dump(pid uint32, name string) error {
	h, err := windows.OpenProcess(windows.PROCESS_ALL_ACCESS, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	defer f.Close()
	r, _, err := windows.NewLazySystemDLL("dbghelp.dll").NewProc("MiniDumpWriteDump").Call(uintptr(h), uintptr(pid), f.Fd(), 0x2|0x4|0x20|0x800|0x1000, 0, 0, 0)
	if r == 0 {
		return err
	}
	return nil
}
