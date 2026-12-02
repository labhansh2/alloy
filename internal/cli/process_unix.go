//go:build darwin || linux

package cli

import (
	"os/exec"
	"syscall"
)

func supportedOS() error { return nil }

func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
