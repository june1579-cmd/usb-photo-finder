//go:build !windows

package app

import (
	"os"
	"path/filepath"
)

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

func exe() string                    { return "movebox" }
func openURL(string) error           { return nil }
func setAuto(string, bool) error     { return nil }
func openWall(string) (bool, string) { return true, "" }
func appleBackups() []string         { return []string{filepath.Join(os.TempDir(), "apple-backup")} }
func junction(to, from string) error { return os.Symlink(from, to) }
