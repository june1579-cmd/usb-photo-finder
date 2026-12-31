//go:build testhook

package main

import (
	"os"
	"runtime"

	"golang.org/x/sys/windows"

	"movebox/internal/signer"
)

// 시험용 빌드에만 들어간다(-tags testhook). 가짜 장치와 가짜 도우미를 끼워, 지우기와 앱 연장까지 진짜 Windows 에서 해 본다.
func init() {
	signer.Program = os.Getenv("MOVEBOX_TEST_SIGNER") // Apple 에 묻지 않는 가짜 도우미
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
