//go:build testhook

package main

import (
	"os"
	"runtime"

	"golang.org/x/sys/windows"
)

// 시험용 빌드에만 들어간다(-tags testhook). 가짜 장치를 끼워, 지우기까지 진짜 Windows 에서 해 본다.
func init() {
	name := os.Getenv("MOVEBOX_TEST_WPD")
	if name == "" {
		return
	}
	ready := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		_ = windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED)
		_, _, _ = windows.NewLazyDLL(name).NewProc("install").Call()
		close(ready)
		select {}
	}()
	<-ready
}
