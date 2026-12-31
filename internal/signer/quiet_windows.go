package signer

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// quiet 는 까만 창이 뜨지 않게 한다.
func quiet(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}
