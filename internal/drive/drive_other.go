//go:build !windows

// Windows 가 아닌 곳에서는 개발과 시험에만 쓴다.
package drive

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Fake 는 시험할 때 외장하드 노릇을 할 폴더들이다.
var Fake []Drive

func Letters() uint32 { return uint32(len(Fake)) }

// Own 은 Windows 가 깔린 드라이브에서 사용자의 사진 폴더가 있는 자리다.
func Own(root string) string { return "" }

func List([]string) []Drive {
	var out []Drive
	for _, d := range Fake {
		if _, err := os.Stat(d.Root); err == nil {
			out = append(out, d)
		}
	}
	return out
}

func ReadBack(path string, off, n int64, w io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	got, err := io.Copy(w, io.NewSectionReader(f, off, n))
	if err == nil && got != n {
		err = io.ErrUnexpectedEOF
	}
	return err
}

func SetTimes(path string, t time.Time) error { return os.Chtimes(path, t, t) }

func Hide(string) {}

func RenameNew(from, to string) error {
	if _, err := os.Lstat(to); err == nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: os.ErrExist}
	}
	return os.Rename(from, to)
}

func KeepAwake() func() { return func() {} }

// Stay 는 Windows 에서만 하는 일이 있다.
func Stay() {}

func Kind(err error) string {
	switch {
	case errors.Is(err, syscall.ENOSPC):
		return "full"
	case errors.Is(err, syscall.EIO), errors.Is(err, syscall.ENODEV), errors.Is(err, syscall.ENOENT):
		return "gone"
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EROFS):
		return "denied"
	case errors.Is(err, syscall.EFBIG):
		return "toobig"
	}
	return ""
}

// Space 는 이 자리가 있는 드라이브의 크기와 남은 자리다.
func Space(path string) (total, free int64) {
	for _, d := range Fake {
		if abs, err := filepath.Abs(d.Root); err == nil && (path == d.Root || path == abs || strings.HasPrefix(path, d.Root+string(filepath.Separator)) || strings.HasPrefix(path, abs+string(filepath.Separator))) {
			if _, err := os.Stat(d.Root); err != nil {
				return 0, 0
			}
			return d.Total, d.Free
		}
	}
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil {
		return 0, 0
	}
	return int64(st.Blocks) * int64(st.Bsize), int64(st.Bavail) * int64(st.Bsize)
}
