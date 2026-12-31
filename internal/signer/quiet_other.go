//go:build !windows

package signer

import "os/exec"

func quiet(*exec.Cmd) {}
