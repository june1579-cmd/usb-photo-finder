package shelf

import (
	"os"
	"syscall"
)

// secret 은 Windows 가 숨기는 파일인지 본다. 시스템 파일과 숨은 폴더는 보이지 않는다.
func secret(i os.FileInfo) bool {
	d, ok := i.Sys().(*syscall.Win32FileAttributeData)
	return ok && d.FileAttributes&(syscall.FILE_ATTRIBUTE_HIDDEN|syscall.FILE_ATTRIBUTE_SYSTEM) != 0
}
