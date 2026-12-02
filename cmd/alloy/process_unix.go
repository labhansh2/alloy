//go:build darwin || linux

package main

import (
	"os/exec"
	"syscall"
)

func supportedOS() error { return nil }

func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
