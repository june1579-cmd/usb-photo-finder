//go:build windows

package app

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func osVersion() string {
	v := windows.RtlGetVersion()
	return fmt.Sprintf("%d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
}

// systemLang 은 처음 열 때 쓸 언어다. Windows 가 한국어면 한국어, 아니면 영어.
func systemLang() string {
	if list, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME); err == nil && len(list) > 0 && !strings.HasPrefix(strings.ToLower(list[0]), "ko") {
		return "en"
	}
	return "ko"
}

func hidden(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	return c
}

// startApple 은 설치되어 있는 'Apple 기기'(또는 iTunes)를 연다. 이 앱이 떠 있어야 아이폰과 통하는 창구가 생긴다.
func startApple(log *Log) bool {
	out, err := hidden("powershell", "-NoProfile", "-NonInteractive", "-Command",
		"$a = Get-StartApps | Where-Object { $_.AppID -like 'AppleInc.AppleDevices*' -or $_.AppID -like 'AppleInc.iTunes*' -or $_.AppID -like '*iTunes.exe' } | Select-Object -First 1; "+
			"if ($a) { Start-Process ('shell:AppsFolder\\' + $a.AppID); 'opened' }").CombinedOutput()
	opened := strings.Contains(string(out), "opened")
	log.Printf("Apple 창구가 닫혀 있어 'Apple 기기'를 엶: %v (%v)", opened, err)
	return opened
}

// openStore 는 Microsoft Store 의 'Apple 기기' 화면을 연다. 설치는 사용자가 직접 누른다.
func openStore() error {
	return hidden("rundll32", "url.dll,FileProtocolHandler", "ms-windows-store://pdp/?ProductId=9NP83LWLPZ9K").Start()
}

func openFolder(root string) error {
	if root == "" {
		return errBusy
	}
	if _, err := os.Stat(root); err != nil { // 아직 옮긴 적이 없어 폴더가 없다
		root = filepath.VolumeName(root) + `\`
	}
	return exec.Command("explorer.exe", root).Start()
}

// openFile 은 파일을 Windows 가 정해 둔 프로그램으로 연다.
func openFile(p string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, name, nil, nil, windows.SW_SHOWNORMAL)
}

// showFile 은 탐색기에서 그 파일을 골라 둔 채 폴더를 연다.
func showFile(p string) error {
	c := exec.Command("explorer.exe")
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + p + `"`} // 탐색기는 따옴표를 이 자리에서만 알아듣는다
	return c.Start()
}

func exe() string {
	p, err := os.Executable()
	if err != nil {
		return ""
	}
	return p
}

func openURL(u string) error {
	return hidden("rundll32", "url.dll,FileProtocolHandler", u).Start()
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// setAuto 는 Windows 를 켤 때 무브박스도 함께(창 없이) 열리게 하거나 그만두게 한다.
func setAuto(program string, on bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if on {
		return k.SetStringValue("MoveBox", `"`+program+`" --tray`)
	}
	if err = k.DeleteValue("MoveBox"); errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

// openWall 은 Windows 방화벽에 이 프로그램을 허용한다. 집과 가게의 공유기가 주는 주소에서 오는 것만 받는다. 관리자 권한이 필요해 Windows 가 사용자에게 묻는다.
func openWall(program string) (bool, string) {
	const rule, near = "MoveBox", "localsubnet,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"
	check := func() bool {
		out, err := hidden("netsh", "advfirewall", "firewall", "show", "rule", "name="+rule, "verbose").Output()
		return err == nil && strings.Contains(strings.ToLower(string(out)), strings.ToLower(filepath.Base(program))) && strings.Contains(string(out), "192.168.0.0")
	}
	line := `/c netsh advfirewall firewall delete rule name=` + rule + ` & netsh advfirewall firewall add rule name=` + rule + ` dir=in action=allow protocol=TCP profile=any remoteip=` + near + ` enable=yes program="` + program + `"`
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString("cmd.exe")
	args, _ := windows.UTF16PtrFromString(line)
	if err := windows.ShellExecute(0, verb, file, args, nil, windows.SW_HIDE); err != nil {
		return false, err.Error() // 사용자가 '아니요'를 누름
	}
	for range 20 {
		time.Sleep(500 * time.Millisecond)
		if check() {
			return true, ""
		}
	}
	return false, "규칙이 보이지 않음"
}

// appleBackups 는 Apple 의 프로그램들이 백업을 찾는 폴더다. Store 에서 받은 앱과 예전 iTunes 가 서로 다른 곳을 본다.
func appleBackups() (out []string) {
	if p := os.Getenv("USERPROFILE"); p != "" {
		out = append(out, filepath.Join(p, "Apple", "MobileSync", "Backup"))
	}
	if p := os.Getenv("APPDATA"); p != "" {
		if _, err := os.Stat(filepath.Join(p, "Apple Computer")); err == nil {
			out = append(out, filepath.Join(p, "Apple Computer", "MobileSync", "Backup"))
		}
	}
	return out
}

// junction 은 폴더 to 가 from 으로 이어지게 한다.
func junction(to, from string) error {
	out, err := hidden("cmd", "/c", "mklink", "/J", to, from).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w %s", err, out)
	}
	return nil
}
