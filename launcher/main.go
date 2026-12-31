//go:build windows

// 소트박스 창. 처음 한 번 실행에 필요한 파일을 풀고, 엔진(Python)을 켠 뒤 그 화면을 보여 준다.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	wopt "github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

//go:embed all:frontend
var page embed.FS

const windowClass = "SortBoxWindow"

type desk struct {
	home  string // SortBox.exe 가 있는 폴더
	ready chan struct{}
	ctx   context.Context

	mu     sync.Mutex
	eng    *engine
	busy   atomic.Bool
	ending atomic.Bool
}

func main() {
	exe, err := os.Executable()
	if err != nil {
		exe = "."
	}
	data := ""
	if base, err := os.UserCacheDir(); err == nil {
		data = filepath.Join(base, "SortBox")
	}
	d := &desk{home: filepath.Dir(exe), ready: make(chan struct{})}
	theme := themeOf(data)
	r, g, b := deep(theme)
	w, h, big := room()
	state := options.Normal
	if big {
		state = options.Maximised
	}
	front, _ := fs.Sub(page, "frontend")
	err = wails.Run(&options.App{
		Title: "소트박스", Width: w, Height: h, MinWidth: 1000, MinHeight: 640, WindowStartState: state,
		BackgroundColour:   options.NewRGB(r, g, b),
		AssetServer:        &assetserver.Options{Assets: front},
		SingleInstanceLock: &options.SingleInstanceLock{UniqueId: "sortbox-7c0d52ae", OnSecondInstanceLaunch: func(options.SecondInstanceData) { d.front() }},
		OnStartup:          func(ctx context.Context) { d.ctx = ctx; close(d.ready) },
		OnDomReady:         func(context.Context) { d.once(theme) },
		OnBeforeClose: func(ctx context.Context) bool {
			if !d.busy.Load() {
				return false
			}
			answer, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: "소트박스", DefaultButton: "No",
				Message: "파일을 옮기거나 복사하는 중입니다.\n닫으면 하던 파일까지만 마치고 멈춥니다. 닫을까요?"})
			return err == nil && answer != "Yes"
		},
		OnShutdown: func(context.Context) { d.stop() },
		Windows:    &wopt.Options{WindowClassName: windowClass, WebviewUserDataPath: filepath.Join(data, "WebView"), Theme: wopt.SystemDefault, DisablePinchZoom: true},
	})
	if err != nil {
		text, _ := windows.UTF16PtrFromString("창을 열지 못했습니다. Microsoft Edge WebView2 가 필요합니다.\n" + err.Error())
		head, _ := windows.UTF16PtrFromString("소트박스")
		_, _ = windows.MessageBox(0, text, head, windows.MB_ICONERROR)
		os.Exit(1)
	}
}

var started sync.Once

func (d *desk) once(theme string) {
	started.Do(func() {
		d.js("theme", theme)
		go d.open()
	})
}

// js 는 첫 화면(frontend/index.html)의 함수를 부른다.
func (d *desk) js(fn string, args ...any) {
	b, _ := json.Marshal(args)
	runtime.WindowExecJS(d.ctx, "window."+fn+"&&"+fn+"(..."+string(b)+")")
}

func (d *desk) open() {
	if err := prepare(d.home, func(done, total int64) { d.js("progress", done, total) }); err != nil {
		d.js("trouble", err.Error())
		return
	}
	d.js("opening")
	quick := 0
	for !d.ending.Load() {
		began := time.Now()
		e, err := startEngine(d.home, d.heard)
		if err != nil {
			d.js("trouble", "엔진을 켜지 못했습니다. 백신 프로그램이 막았을 수 있습니다.\n"+err.Error())
			return
		}
		d.mu.Lock()
		d.eng = e
		d.mu.Unlock()
		if d.ending.Load() {
			e.close()
			return
		}
		tail := e.wait() // 창을 닫을 때까지 여기서 기다린다
		d.busy.Store(false)
		if d.ending.Load() {
			return
		}
		if time.Since(began) < 30*time.Second {
			if quick++; quick > 2 {
				runtime.WindowExecJS(d.ctx, "location.replace('http://wails.localhost/')")
				time.Sleep(time.Second)
				d.js("theme", themeOf(dataDir()))
				d.js("trouble", "엔진이 자꾸 멈춥니다.\n"+tail)
				return
			}
		}
	}
}

// heard 는 엔진이 한 말에 답한다.
func (d *desk) heard(m map[string]any, say func(map[string]any)) {
	if url, ok := m["ready"].(string); ok && strings.HasPrefix(url, "http://127.0.0.1:") {
		b, _ := json.Marshal(url)
		runtime.WindowExecJS(d.ctx, "location.replace("+string(b)+")")
	}
	if b, ok := m["busy"].(bool); ok {
		if was := d.busy.Swap(b); was && !b {
			d.flash()
		}
	}
	if m["ask"] == "front" { // 앞에 있는 창만 줄 수 있는 허락이라 엔진 대신 여기서 준다
		_, _, _ = allow.Call(0xFFFFFFFF)
		say(map[string]any{"n": m["n"], "value": true})
	}
	if m["ask"] == "folder" {
		title, _ := m["title"].(string)
		go func() {
			picked, err := runtime.OpenDirectoryDialog(d.ctx, runtime.OpenDialogOptions{Title: title, CanCreateDirectories: true})
			if err != nil {
				picked = ""
			}
			say(map[string]any{"n": m["n"], "value": picked})
		}()
	}
}

func (d *desk) stop() {
	d.ending.Store(true)
	d.mu.Lock()
	e := d.eng
	d.mu.Unlock()
	if e != nil {
		e.close()
	}
}

func (d *desk) front() {
	<-d.ready
	runtime.WindowUnminimise(d.ctx)
	runtime.WindowShow(d.ctx)
}

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	find   = user32.NewProc("FindWindowW")
	flash  = user32.NewProc("FlashWindowEx")
	top    = user32.NewProc("GetForegroundWindow")
	allow  = user32.NewProc("AllowSetForegroundWindow")
	params = user32.NewProc("SystemParametersInfoW")
	dpi    = user32.NewProc("GetDpiForSystem")
)

// flash 는 다른 일을 하던 사용자에게 작업 표시줄을 깜박여 끝났음을 알린다.
func (d *desk) flash() {
	class, _ := windows.UTF16PtrFromString(windowClass)
	h, _, _ := find.Call(uintptr(unsafe.Pointer(class)), 0)
	if now, _, _ := top.Call(); h == 0 || now == h {
		return
	}
	info := struct {
		size    uint32
		window  uintptr
		flags   uint32
		count   uint32
		timeout uint32
	}{window: h, flags: 2 | 12, count: 4}
	info.size = uint32(unsafe.Sizeof(info))
	_, _, _ = flash.Call(uintptr(unsafe.Pointer(&info)))
}

// room 은 화면에 맞는 창 크기를 돌려준다. 화면이 작으면 가득 채워 연다.
func room() (int, int, bool) {
	var r struct{ l, t, r, b int32 }
	_, _, _ = params.Call(0x30, 0, uintptr(unsafe.Pointer(&r)), 0) // SPI_GETWORKAREA
	n, _, _ := dpi.Call()
	if n == 0 {
		n = 96
	}
	w, h := int(r.r-r.l)*96/int(n), int(r.b-r.t)*96/int(n)
	if w <= 0 || h <= 0 {
		return 1280, 820, false
	}
	return min(1360, max(1000, w*9/10)), min(900, max(640, h*9/10)), w < 1320 || h < 760
}

func dataDir() string {
	base, _ := os.UserCacheDir()
	return filepath.Join(base, "SortBox")
}

func themeOf(data string) string {
	b, _ := os.ReadFile(filepath.Join(data, "theme.txt"))
	switch t := strings.TrimSpace(string(b)); t {
	case "night", "forest", "plum", "mono":
		return t
	}
	return "sea"
}

func dark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err == nil && v == 0
}

func deep(theme string) (uint8, uint8, uint8) {
	c := map[string][2]uint32{"sea": {0x073b40, 0x052a2e}, "night": {0x181e54, 0x12163f}, "forest": {0x183d26, 0x0f2b19}, "plum": {0x4a163e, 0x36102d}, "mono": {0x222222, 0x0a0a0a}}[theme]
	v := c[0]
	if dark() {
		v = c[1]
	}
	return uint8(v >> 16), uint8(v >> 8), uint8(v)
}
