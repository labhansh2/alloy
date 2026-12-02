//go:build !darwin && !linux

package main

import (
	"errors"
	"os/exec"
)

func supportedOS() error {
	return errors.New("managed servers currently require macOS or Linux; Windows user-private ACL support is not implemented")
}

func detach(cmd *exec.Cmd) {}
