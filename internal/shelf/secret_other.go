//go:build !windows

package shelf

import "os"

func secret(os.FileInfo) bool { return false }
