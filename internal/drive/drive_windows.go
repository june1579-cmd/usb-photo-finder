//go:build windows

package drive

import (
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Letters 는 지금 있는 드라이브 문자들이다. 디스크를 깨우지 않아 자주 불러도 된다.
func Letters() uint32 {
	n, _ := windows.GetLogicalDrives()
	return n
}

// List 는 파일을 넣을 수 있는 드라이브들이다. places 는 드라이브 문자 없이 직접 고른 네트워크 폴더다.
func List(places []string) []Drive {
	// 빈 카드 리더에 '디스크를 넣으세요' 창이 뜨지 않게 한다
	old := windows.SetErrorMode(windows.SEM_FAILCRITICALERRORS)
	defer windows.SetErrorMode(old)
	mask := Letters()
	var out []Drive
	var far []string
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		p, _ := windows.UTF16PtrFromString(root)
		switch windows.GetDriveType(p) {
		case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK:
			if d, ok := look(root); ok {
				out = append(out, d)
			}
		case windows.DRIVE_REMOTE:
			far = append(far, root)
		}
	}
	for _, d := range lookFar(append(far, places...)) {
		if !slices.ContainsFunc(out, func(o Drive) bool { return o.Network && o.Serial == d.Serial }) { // 같은 곳을 문자와 주소로 두 번 보이지 않는다
			out = append(out, d)
		}
	}
	return out
}

func look(root string) (Drive, bool) {
	p, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return Drive{}, false
	}
	kind := windows.GetDriveType(p)
	label, fs := make([]uint16, 261), make([]uint16, 261)
	var serial, flags uint32
	if windows.GetVolumeInformation(p, &label[0], uint32(len(label)), &serial, nil, &flags, &fs[0], uint32(len(fs))) != nil {
		return Drive{}, false // 카드가 없는 리더, 꺼져 있는 네트워크 드라이브
	}
	const readOnly = 0x00080000
	if flags&readOnly != 0 {
		return Drive{}, false
	}
	d := Drive{Root: root, Label: windows.UTF16ToString(label), FS: windows.UTF16ToString(fs), Serial: fmt.Sprintf("%08X", serial)}
	var avail, total uint64
	if windows.GetDiskFreeSpaceEx(p, &avail, &total, nil) != nil || total == 0 {
		return Drive{}, false
	}
	d.Total, d.Free = int64(total), int64(avail)
	if d.Network = kind == windows.DRIVE_REMOTE || strings.HasPrefix(root, `\\`); d.Network {
		at := root
		if !strings.HasPrefix(root, `\\`) {
			at = remote(root[:2])
		}
		h := fnv.New64a()
		h.Write([]byte(strings.ToLower(strings.Trim(at, `\`))))
		d.Serial = fmt.Sprintf("N%016X", h.Sum64())
		if d.Label == "" {
			d.Label = at[strings.LastIndex(strings.TrimRight(at, `\`), `\`)+1:]
			d.Label = strings.Trim(d.Label, `\`)
		}
		return d, true
	}
	d.System = root[:2] == strings.ToUpper(os.Getenv("SystemDrive"))
	d.Stick = kind == windows.DRIVE_REMOVABLE
	d.External = !d.System && (d.Stick || overUSB(root[:2]))
	for _, name := range []string{`PRIVATE\M4ROOT`, `PRIVATE\AVCHD`, "DCIM", `AVF_INFO`} {
		if st, err := os.Stat(root + name); err == nil && st.IsDir() {
			d.Camera = d.External
		}
	}
	return d, true
}

// 꺼져 있는 네트워크 드라이브는 답하는 데 수십 초가 걸리기도 한다. 따로 물어 두고, 화면은 아는 것만 먼저 보여 준다.
var far struct {
	mu    sync.Mutex
	known map[string]*farDrive
}

type farDrive struct {
	d    Drive
	ok   bool
	busy bool
	at   time.Time
}

func lookFar(roots []string) (out []Drive) {
	if len(roots) == 0 {
		return nil
	}
	far.mu.Lock()
	if far.known == nil {
		far.known = map[string]*farDrive{}
	}
	var wait sync.WaitGroup
	for _, r := range roots {
		k := far.known[r]
		if k == nil {
			k = &farDrive{}
			far.known[r] = k
		}
		if k.busy || time.Since(k.at) < 8*time.Second && k.ok {
			continue
		}
		k.busy = true
		wait.Add(1)
		go func() {
			defer wait.Done()
			d, ok := look(r)
			far.mu.Lock()
			k.d, k.ok, k.busy, k.at = d, ok, false, time.Now()
			far.mu.Unlock()
		}()
	}
	far.mu.Unlock()
	done := make(chan struct{})
	go func() { wait.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(1500 * time.Millisecond):
	}
	far.mu.Lock()
	defer far.mu.Unlock()
	for _, r := range roots {
		if k := far.known[r]; k.ok {
			out = append(out, k.d)
		}
	}
	return out
}

var getConnection = windows.NewLazySystemDLL("mpr.dll").NewProc("WNetGetConnectionW")

// remote 는 네트워크 드라이브의 원래 주소다.
func remote(letter string) string {
	p, _ := windows.UTF16PtrFromString(letter)
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	if r, _, _ := getConnection.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n))); r != 0 {
		return letter
	}
	return windows.UTF16ToString(buf)
}

// Own 은 Windows 가 깔린 드라이브에서 사용자의 사진 폴더가 있는 자리다(Users\이름\Pictures).
// OneDrive 로 옮겨 둔 사진 폴더는 쓰지 않는다. 사진이 모두 인터넷에 올라가 용량을 다 쓰게 된다.
func Own(root string) string {
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Pictures, windows.FOLDERID_Profile} {
		p, err := windows.KnownFolderPath(id, 0)
		if err != nil || strings.Contains(strings.ToLower(p), "onedrive") {
			continue
		}
		if rel, ok := Under(root, p); ok && rel != "." {
			return rel
		}
	}
	return ""
}

// overUSB 는 드라이브가 USB 로 이어져 있는지 묻는다.
func overUSB(letter string) bool {
	name, _ := windows.UTF16PtrFromString(`\\.\` + letter)
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	const queryProperty = 0x2D1400
	query := [3]uint32{} // StorageDeviceProperty, PropertyStandardQuery
	out := make([]byte, 1024)
	var got uint32
	if windows.DeviceIoControl(h, queryProperty, (*byte)(unsafe.Pointer(&query)), uint32(unsafe.Sizeof(query)), &out[0], uint32(len(out)), &got, nil) != nil || got < 32 {
		return false
	}
	bus := *(*uint32)(unsafe.Pointer(&out[28])) // STORAGE_DEVICE_DESCRIPTOR.BusType
	return bus == 7 || bus == 4                 // USB, 1394
}

const block = 1 << 20

// ReadBack 은 off 부터 n 바이트를 Windows 의 임시 저장(캐시)이 아니라 디스크에서 직접 다시 읽어 w 에 넘긴다.
// off 는 1MB 의 배수여야 한다. 아직 디스크에 내려가지 않은 내용은 Windows 가 먼저 적은 뒤 읽는다.
func ReadBack(path string, off, n int64, w io.Writer) error {
	p, err := windows.UTF16PtrFromString(long(path))
	if err != nil {
		return err
	}
	open := func(more uint32) (windows.Handle, error) {
		return windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
			windows.OPEN_EXISTING, more|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
	}
	h, err := open(windows.FILE_FLAG_NO_BUFFERING)
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) { // 직접 읽기를 모르는 네트워크 드라이브
		h, err = open(0)
	}
	if err != nil {
		return &os.PathError{Op: "readback", Path: path, Err: err}
	}
	defer windows.CloseHandle(h)
	if _, err = windows.Seek(h, off, io.SeekStart); err != nil {
		return &os.PathError{Op: "readback", Path: path, Err: err}
	}
	buf := aligned(block)
	for n > 0 {
		var got uint32
		if err = windows.ReadFile(h, buf, &got, nil); err != nil && !errors.Is(err, windows.ERROR_HANDLE_EOF) {
			return &os.PathError{Op: "readback", Path: path, Err: err}
		}
		if got == 0 {
			return io.ErrUnexpectedEOF
		}
		use := min(int64(got), n)
		if _, err = w.Write(buf[:use]); err != nil {
			return err
		}
		n -= use
	}
	return nil
}

// aligned 는 디스크를 직접 읽을 때 필요한, 4KB 자리에 맞춘 그릇이다.
func aligned(n int) []byte {
	raw := make([]byte, n+4096)
	skip := 0
	if r := uintptr(unsafe.Pointer(&raw[0])) & 4095; r != 0 {
		skip = int(4096 - r)
	}
	return raw[skip : skip+n : skip+n]
}

// long 은 260자가 넘는 자리도 다룰 수 있게 한다.
func long(path string) string {
	if len(path) < 240 || strings.HasPrefix(path, `\\?\`) {
		return path
	}
	if strings.HasPrefix(path, `\\`) {
		return `\\?\UNC` + filepath.Clean(path)[1:]
	}
	return `\\?\` + filepath.Clean(path)
}

// SetTimes 는 만든 날짜와 고친 날짜를 찍은 때로 맞춘다.
func SetTimes(path string, t time.Time) error {
	p, err := windows.UTF16PtrFromString(long(path))
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.FILE_WRITE_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if low := time.Date(1980, 1, 2, 0, 0, 0, 0, time.UTC); t.Before(low) { // exFAT 는 1980년보다 이른 날짜를 적지 못한다
		t = low
	}
	ft := windows.NsecToFiletime(t.UnixNano())
	return windows.SetFileTime(h, &ft, nil, &ft)
}

// Hide 는 폴더를 탐색기에서 숨긴다.
func Hide(path string) {
	if p, err := windows.UTF16PtrFromString(path); err == nil {
		_ = windows.SetFileAttributes(p, windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_DIRECTORY)
	}
}

// RenameNew 는 이름을 바꾼다. 그 이름이 이미 있으면 덮어쓰지 않고 오류를 낸다.
func RenameNew(from, to string) error {
	a, err := windows.UTF16PtrFromString(long(from))
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(long(to))
	if err != nil {
		return err
	}
	if err = windows.MoveFileEx(a, b, 0); err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

var setThreadExecutionState = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")

// Stay 는 절전까지의 시간을 처음부터 다시 세게 한다(ES_SYSTEM_REQUIRED). 화면은 꺼져도 된다.
func Stay() { setThreadExecutionState.Call(1) }

// KeepAwake 는 옮기는 동안 PC 가 저절로 절전에 들어가지 않게 한다. 돌려준 함수를 부르면 되돌린다.
func KeepAwake() func() {
	stop := make(chan struct{})
	go func() {
		for {
			Stay()
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Second):
			}
		}
	}()
	return func() { close(stop) }
}

// Kind 는 디스크 오류를 화면에서 안내할 수 있는 까닭으로 바꾼다.
func Kind(err error) string {
	var code syscall.Errno
	if !errors.As(err, &code) {
		return ""
	}
	switch windows.Errno(code) {
	case windows.ERROR_DISK_FULL, windows.ERROR_HANDLE_DISK_FULL:
		return "full"
	case windows.ERROR_BAD_NETPATH, windows.ERROR_NETNAME_DELETED, windows.ERROR_UNEXP_NET_ERR, windows.ERROR_NETWORK_UNREACHABLE, windows.ERROR_BAD_NET_NAME, windows.ERROR_SEM_TIMEOUT, // 네트워크가 끊김
		windows.ERROR_NOT_READY, windows.ERROR_DEVICE_NOT_CONNECTED, windows.ERROR_NO_SUCH_DEVICE, windows.ERROR_DEV_NOT_EXIST, windows.ERROR_PATH_NOT_FOUND,
		windows.ERROR_IO_DEVICE, windows.ERROR_GEN_FAILURE, windows.ERROR_INVALID_DRIVE, windows.ERROR_FILE_INVALID, windows.ERROR_DEVICE_REMOVED:
		return "gone"
	case windows.ERROR_WRITE_PROTECT, windows.ERROR_ACCESS_DENIED:
		return "denied"
	case windows.ERROR_FILE_TOO_LARGE:
		return "toobig"
	}
	return ""
}

// Space 는 이 자리가 있는 드라이브의 크기와 남은 자리다. 연결되어 있지 않으면 0 이다.
func Space(path string) (total, free int64) {
	vol := filepath.VolumeName(path)
	if vol == "" {
		return 0, 0
	}
	p, err := windows.UTF16PtrFromString(vol + `\`)
	if err != nil {
		return 0, 0
	}
	var avail, all uint64
	if windows.GetDiskFreeSpaceEx(p, &avail, &all, nil) != nil {
		return 0, 0
	}
	return int64(all), int64(avail)
}
