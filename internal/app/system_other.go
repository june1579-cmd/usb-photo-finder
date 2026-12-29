//go:build !windows

package app

func osVersion() string { return "(개발용)" }

func startApple(*Log) bool { return false }

func openStore() error { return nil }

func openFolder(string) error { return nil }
