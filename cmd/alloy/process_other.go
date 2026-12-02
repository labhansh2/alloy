//go:build !darwin && !linux

package main

import (
	"context"
	"errors"
	"os/exec"
)

func supportedOS() error {
	return errors.New("managed servers currently require macOS or Linux; Windows user-private ACL support is not implemented")
}

func detach(cmd *exec.Cmd) {}

func runForeground(ctx context.Context, cmd *exec.Cmd) error { return supportedOS() }

func runForegroundObserved(ctx context.Context, cmd *exec.Cmd, started func() error) error {
	return supportedOS()
}
