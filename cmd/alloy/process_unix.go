//go:build darwin || linux

package main

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

func supportedOS() error { return nil }

func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func runForeground(ctx context.Context, cmd *exec.Cmd) error {
	return runForegroundObserved(ctx, cmd, nil)
}

func runForegroundObserved(ctx context.Context, cmd *exec.Cmd, started func() error) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}

	if started != nil {
		if err := started(); err != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Wait()

			return err
		}
	}

	done := make(chan struct{})
	finished := make(chan struct{})

	go func() {
		defer close(finished)

		select {
		case <-done:
			return
		case <-ctx.Done():
		}

		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)

		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()

		// A launcher may exit before its descendants. Give the entire group
		// the grace period rather than orphaning or immediately killing them.
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				if syscall.Kill(-cmd.Process.Pid, 0) == syscall.ESRCH {
					return
				}
			case <-timer.C:
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				return
			}
		}
	}()

	err := cmd.Wait()

	close(done)
	<-finished

	if ctx.Err() != nil {
		return ctx.Err()
	}

	return err
}
