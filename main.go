//go:build windows

// 무브박스: 아이폰과 갤럭시의 사진과 동영상을 케이블로 고른 드라이브에 옮기고, 검사를 마친 것을 휴대폰에서 지운다.
package main

import (
	"context"
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"unsafe"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	wopt "github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"

	"movebox/internal/app"
)

//go:embed all:frontend
var files embed.FS

const (
	windowClass = "MoveBoxWindow"
	lockID      = "movebox-5b1f7f0e"
)

// running 은 무브박스가 이미 열려 있는지 본다. 열려 있으면 여기서는 아무것도 시작하지 않는다. 창 틀(wails)이 열려 있는 창을 불러내고 이 프로그램을 끝낸다.
func running() bool {
	name, _ := windows.UTF16PtrFromString("wails-app-" + lockID + "sim")
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
	if err != nil {
		return false
	}
	_ = windows.CloseHandle(h)
	return true
}

func main() {
	exe, err := os.Executable()
	if err != nil {
		exe = "."
	}
	core := app.New(filepath.Dir(exe))
	page, _ := fs.Sub(files, "frontend")
	data := ""
	if base, err := os.UserCacheDir(); err == nil {
		data = filepath.Join(base, "MoveBox", "WebView")
	}
	d := &desk{core: core, ready: make(chan struct{})}
	d.tray = newTray(core.Say, d.front, d.quit)
	quiet := slices.Contains(os.Args[1:], "--tray") && core.Wanted() // Windows 와 함께 시작할 때는 창 없이 서버만 연다
	first := !running()
	if first {
		core.Start(d) // 창이 그려지는 동안 사진 목록을 읽어 둔다
	}
	r, g, b := core.Color()
	err = wails.Run(&options.App{
		Title: core.Say("title"), Width: 1180, Height: 780, MinWidth: 960, MinHeight: 600,
		BackgroundColour:   options.NewRGB(r, g, b),
		StartHidden:        quiet,
		AssetServer:        &assetserver.Options{Assets: page, Handler: core.Handler()},
		SingleInstanceLock: &options.SingleInstanceLock{UniqueId: lockID, OnSecondInstanceLaunch: func(options.SecondInstanceData) { d.front() }},
		OnStartup: func(ctx context.Context) {
			d.ctx = ctx
			close(d.ready)
			if !first { // 앞의 것이 막 끝나던 참이라 이 프로그램이 이어받았다
				core.Start(d)
			}
		},
		OnBeforeClose: func(ctx context.Context) bool {
			if core.Stays() && !d.quitting.Load() { // 아이폰 앱의 서버는 창을 닫아도 계속 켜 둔다
				runtime.WindowHide(ctx)
				if core.CloudFirstHide() {
					d.tray.tell(core.Say("trayHead"), core.Say("trayText"))
				}
				return true
			}
			if !core.Busy() {
				return false
			}
			answer, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: core.Say("title"), DefaultButton: "No", Message: core.Say("closing")})
			if err == nil && answer != "Yes" {
				d.quitting.Store(false)
				return true
			}
			return false
		},
		OnShutdown: func(context.Context) { d.tray.set(false); core.Close() },
		Windows:    &wopt.Options{WindowClassName: windowClass, WebviewUserDataPath: data, Theme: wopt.SystemDefault, DisablePinchZoom: true, IsZoomControlEnabled: false},
	})
	if err != nil {
		text, _ := windows.UTF16PtrFromString(core.Say("window") + "\n" + err.Error())
		head, _ := windows.UTF16PtrFromString(core.Say("title"))
		_, _ = windows.MessageBox(0, text, head, windows.MB_ICONERROR)
		os.Exit(1)
	}
}

// desk 는 창이 해 주는 일이다. 창이 열리기 전에 부르면 열릴 때까지 기다린다.
type desk struct {
	core  *app.App
	ready chan struct{}
	ctx   context.Context
	tray  *tray

	quitting atomic.Bool
}

func (d *desk) quit() {
	<-d.ready
	d.quitting.Store(true)
	runtime.Quit(d.ctx)
}

// Tray 는 시계 옆의 그림을 넣거나 뺀다.
func (d *desk) Tray(on bool) { d.tray.set(on) }

// Tell 은 시계 옆에 알림을 띄운다. 누르면 창이 열린다.
func (d *desk) Tell(head, text string) bool { return d.tray.tell(head, text) }

func (d *desk) front() {
	<-d.ready
	runtime.WindowUnminimise(d.ctx)
	runtime.WindowShow(d.ctx)
}

func (d *desk) PickFolder(head, start string) string {
	<-d.ready
	picked, err := runtime.OpenDirectoryDialog(d.ctx, runtime.OpenDialogOptions{Title: head, DefaultDirectory: start, CanCreateDirectories: true})
	if err != nil {
		return ""
	}
	return picked
}

func (d *desk) PickFiles(head, start string) []string {
	<-d.ready
	picked, err := runtime.OpenMultipleFilesDialog(d.ctx, runtime.OpenDialogOptions{Title: head, DefaultDirectory: start})
	if err != nil {
		return nil
	}
	return picked
}

func (d *desk) Title(text string) {
	<-d.ready
	if name := d.core.Say("title"); text == "" {
		text = name
	} else {
		text += " - " + name
	}
	runtime.WindowSetTitle(d.ctx, text)
}

// Paint 는 고른 색상으로 창의 바탕을 바꾼다. 창 크기를 바꿀 때 잠깐 보이는 색이다.
func (d *desk) Paint(r, g, b uint8) {
	<-d.ready
	runtime.WindowSetBackgroundColour(d.ctx, r, g, b, 255)
}

var (
	user32      = windows.NewLazySystemDLL("user32.dll")
	findWindow  = user32.NewProc("FindWindowW")
	flashWindow = user32.NewProc("FlashWindowEx")
)

// Attention 은 다른 일을 하던 사용자에게 작업 표시줄을 깜박여 끝났음을 알린다.
func (d *desk) Attention() {
	class, _ := windows.UTF16PtrFromString(windowClass)
	h, _, _ := findWindow.Call(uintptr(unsafe.Pointer(class)), 0)
	if h == 0 {
		return
	}
	info := struct {
		size    uint32
		window  uintptr
		flags   uint32
		count   uint32
		timeout uint32
	}{window: h, flags: 2 | 12, count: 4} // 작업 표시줄만, 창을 볼 때까지
	info.size = uint32(unsafe.Sizeof(info))
	_, _, _ = flashWindow.Call(uintptr(unsafe.Pointer(&info)))
}
