package main

import (
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// addIcon 은 바탕 화면에 sort 아이콘을 한 번만 만든다. 사용자가 지우면 다시 만들지 않는다.
func addIcon(exe, data string) error {
	mark := filepath.Join(data, "desktop.txt")
	if exists(mark) {
		return nil
	}
	desktop, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	if err != nil {
		return err
	}
	if lnk := filepath.Join(desktop, "sort.lnk"); !exists(lnk) {
		if err = shortcut(lnk, exe, "사진과 동영상 정리"); err != nil {
			return err
		}
	}
	return os.WriteFile(mark, []byte(exe), 0o644)
}

var (
	ole32  = windows.NewLazySystemDLL("ole32.dll")
	create = ole32.NewProc("CoCreateInstance")
)

type unknown struct{ table *[21]uintptr }

func (u *unknown) call(n int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(u.table[n], append([]uintptr{uintptr(unsafe.Pointer(u))}, args...)...)
	if int32(r) < 0 {
		return fmt.Errorf("바로 가기 %d: 0x%08x", n, uint32(r))
	}
	return nil
}

func shortcut(lnk, target, about string) error {
	goruntime.LockOSThread()
	defer goruntime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil || err == syscall.Errno(1) {
		defer windows.CoUninitialize()
	}
	class := windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}} // ShellLink
	link := windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}  // IShellLinkW
	saver := windows.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}} // IPersistFile
	var l, f *unknown
	if r, _, _ := create.Call(uintptr(unsafe.Pointer(&class)), 0, 1, uintptr(unsafe.Pointer(&link)), uintptr(unsafe.Pointer(&l))); int32(r) < 0 || l == nil {
		return fmt.Errorf("바로 가기를 만들지 못함: 0x%08x", uint32(r))
	}
	defer l.call(2)
	text := func(s string) uintptr { p, _ := windows.UTF16PtrFromString(s); return uintptr(unsafe.Pointer(p)) }
	for _, step := range []struct {
		n    int
		args []uintptr
	}{{20, []uintptr{text(target)}}, {9, []uintptr{text(filepath.Dir(target))}}, {7, []uintptr{text(about)}}, {17, []uintptr{text(target), 0}}} {
		if err := l.call(step.n, step.args...); err != nil {
			return err
		}
	}
	if err := l.call(0, uintptr(unsafe.Pointer(&saver)), uintptr(unsafe.Pointer(&f))); err != nil {
		return err
	}
	defer f.call(2)
	return f.call(6, text(lnk), 1)
}
