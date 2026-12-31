package main

import (
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// 시계 옆의 작은 그림. 아이폰 앱의 서버를 켜 두면 창을 닫아도 여기에 남아 있고, 누르면 창이 다시 열린다.

var (
	shell32          = windows.NewLazySystemDLL("shell32.dll")
	kernel32         = windows.NewLazySystemDLL("kernel32.dll")
	notifyIcon       = shell32.NewProc("Shell_NotifyIconW")
	getModuleHandle  = kernel32.NewProc("GetModuleHandleW")
	registerClass    = user32.NewProc("RegisterClassExW")
	createWindow     = user32.NewProc("CreateWindowExW")
	defWindowProc    = user32.NewProc("DefWindowProcW")
	getMessage       = user32.NewProc("GetMessageW")
	dispatchMessage  = user32.NewProc("DispatchMessageW")
	sendMessage      = user32.NewProc("SendMessageW")
	registerMessage  = user32.NewProc("RegisterWindowMessageW")
	loadImage        = user32.NewProc("LoadImageW")
	createPopupMenu  = user32.NewProc("CreatePopupMenu")
	destroyMenu      = user32.NewProc("DestroyMenu")
	appendMenu       = user32.NewProc("AppendMenuW")
	trackPopupMenu   = user32.NewProc("TrackPopupMenu")
	setForeground    = user32.NewProc("SetForegroundWindow")
	getCursorPos     = user32.NewProc("GetCursorPos")
	getSystemMetrics = user32.NewProc("GetSystemMetrics")
)

const (
	trayMouse = 0x8000 + 1 // 그림을 눌렀을 때
	trayShow  = 0x8000 + 2
	trayHide  = 0x8000 + 3
	trayTell  = 0x8000 + 4
	trayDone  = 0x8000 + 5
)

type notifyData struct {
	size                uint32
	window              uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, stateMask    uint32
	info                [256]uint16
	version             uint32
	title               [64]uint16
	infoFlags           uint32
	guid                windows.GUID
	balloon             uintptr
}

type tray struct {
	say        func(string) string
	open, quit func()
	once       sync.Once
	ready      chan struct{}
	window     uintptr
	icon       uintptr
	reborn     uintptr // 탐색기가 다시 시작하면 오는 알림. 그림을 다시 넣어야 한다
	on         bool
	brief      bool // 알림을 띄우느라 잠깐 넣은 그림

	telling    sync.Mutex
	head, text string
	shown      bool
}

func newTray(say func(string) string, open, quit func()) *tray {
	return &tray{say: say, open: open, quit: quit, ready: make(chan struct{})}
}

func (t *tray) send(what uintptr) {
	t.once.Do(func() { go t.run() })
	<-t.ready
	sendMessage.Call(t.window, what, 0, 0) // 끝낼 때 그림이 남지 않게 다 될 때까지 기다린다
}

func (t *tray) set(on bool) {
	if on {
		t.send(trayShow)
	} else {
		t.send(trayHide)
	}
}

// tell 은 알림을 띄운다. 그림이 없을 때는 알림이 보이는 동안만 넣는다.
func (t *tray) tell(head, text string) bool {
	t.telling.Lock()
	defer t.telling.Unlock()
	t.head, t.text = head, text
	t.send(trayTell)
	time.AfterFunc(time.Minute, func() { t.send(trayDone) })
	return t.shown
}

func wide(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

func (t *tray) run() {
	runtime.LockOSThread()
	module, _, _ := getModuleHandle.Call(0)
	class := wide("MoveBoxTray")
	c := struct {
		size, style            uint32
		proc                   uintptr
		classExtra, wndExtra   int32
		instance, icon, cursor uintptr
		background             uintptr
		menu, name             *uint16
		small                  uintptr
	}{proc: syscall.NewCallback(t.proc), instance: module, name: class}
	c.size = uint32(unsafe.Sizeof(c))
	registerClass.Call(uintptr(unsafe.Pointer(&c)))
	w, _, _ := getSystemMetrics.Call(49) // SM_CXSMICON
	h, _, _ := getSystemMetrics.Call(50)
	t.icon, _, _ = loadImage.Call(module, uintptr(unsafe.Pointer(wide("APP"))), 1, w, h, 0)
	t.reborn, _, _ = registerMessage.Call(uintptr(unsafe.Pointer(wide("TaskbarCreated"))))
	t.window, _, _ = createWindow.Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, 0, module, 0)
	close(t.ready)
	var m [8]uintptr // MSG
	for {
		if r, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			return
		}
		dispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (t *tray) note(how uintptr, more func(d *notifyData)) bool {
	d := notifyData{window: t.window, id: 1, flags: 1 | 2 | 4, callback: trayMouse, icon: t.icon}
	d.size = uint32(unsafe.Sizeof(d))
	copy(d.tip[:127], windows.StringToUTF16(t.say("trayTip")))
	if more != nil {
		more(&d)
	}
	ok, _, _ := notifyIcon.Call(how, uintptr(unsafe.Pointer(&d)))
	return ok != 0
}

func (t *tray) proc(window, message, w, l uintptr) uintptr {
	switch message {
	case trayShow:
		how := uintptr(0)
		if t.on || t.brief { // 이미 있으면 말만 새로 한다
			how = 1
		}
		t.on, t.brief = true, false
		t.note(how, nil)
	case trayHide:
		if t.on || t.brief {
			t.on, t.brief = false, false
			t.note(2, nil)
		}
	case trayDone:
		if t.brief {
			t.brief = false
			t.note(2, nil)
		}
	case trayTell:
		if !t.on && !t.brief {
			t.brief = true
			t.note(0, nil)
		}
		t.shown = t.note(1, func(d *notifyData) {
			d.flags |= 16
			d.infoFlags = 1
			copy(d.title[:63], windows.StringToUTF16(t.head))
			copy(d.info[:255], windows.StringToUTF16(t.text))
		})
	case t.reborn:
		if t.on {
			t.note(0, nil)
		}
	case trayMouse:
		switch l & 0xFFFF {
		case 0x0202, 0x0405: // 왼쪽 단추, 알림 풍선을 누름
			go t.open()
		case 0x0205:
			t.menu()
		}
	default:
		r, _, _ := defWindowProc.Call(window, message, w, l)
		return r
	}
	return 0
}

func (t *tray) menu() {
	m, _, _ := createPopupMenu.Call()
	defer destroyMenu.Call(m)
	appendMenu.Call(m, 0, 1, uintptr(unsafe.Pointer(wide(t.say("trayOpen")))))
	appendMenu.Call(m, 0, 2, uintptr(unsafe.Pointer(wide(t.say("trayQuit")))))
	var at struct{ x, y int32 }
	getCursorPos.Call(uintptr(unsafe.Pointer(&at)))
	setForeground.Call(t.window) // 그러지 않으면 다른 곳을 눌러도 메뉴가 닫히지 않는다
	picked, _, _ := trackPopupMenu.Call(m, 0x0100|0x0002, uintptr(at.x), uintptr(at.y), 0, t.window, 0)
	switch picked {
	case 1:
		go t.open()
	case 2:
		go t.quit()
	}
}
