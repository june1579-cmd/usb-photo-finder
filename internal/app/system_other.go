//go:build !windows

package app

import "os"

func osVersion() string { return "(개발용)" }

// systemLang 은 처음 열 때 쓸 언어다.
func systemLang() string {
	if os.Getenv("MOVEBOX_LANG") == "en" {
		return "en"
	}
	return "ko"
}

func startApple(*Log) bool { return false }

func openStore() error { return nil }

func openFolder(string) error { return nil }
