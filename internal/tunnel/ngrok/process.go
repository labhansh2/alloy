// Package ngrok owns an ngrok CLI process, its startup announcement, and cleanup.
package ngrok

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os/exec"
	"strconv"
	"time"
)

type Config struct {
	Executable     string
	StartupTimeout time.Duration
	command        func(context.Context, string, ...string) *exec.Cmd
}

type Session struct {
	url    string
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

type announcement struct {
	url string
	err error
}

func Open(ctx context.Context, target string, config Config) (*Session, error) {
	u, err := url.Parse(target)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Path != "" || u.Port() == "" {
		return nil, errors.New("ngrok target must be an HTTP loopback origin with an explicit port")
	}

	if ip := net.ParseIP(u.Hostname()); ip == nil || !ip.IsLoopback() {
		return nil, errors.New("ngrok target must use a literal loopback IP")
	}

	if port, err := strconv.Atoi(u.Port()); err != nil || port < 1 || port > 65535 {
		return nil, errors.New("ngrok target requires a valid port")
	}

	if config.StartupTimeout < 0 {
		return nil, errors.New("invalid ngrok startup timeout")
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if config.StartupTimeout == 0 {
		config.StartupTimeout = 30 * time.Second
	}

	if config.Executable == "" {
		config.Executable = "ngrok"
	}

	if config.command == nil {
		config.command = exec.CommandContext
	}

	processCtx, cancel := context.WithCancel(ctx)
	cmd := config.command(processCtx, config.Executable,
		"http", target, "--log=stdout", "--log-format=json", "--log-level=info", "--inspect=false")
	// Do not inherit interactive stdin or expose raw agent diagnostics: config
	// and provider errors may contain credentials. Ngrok authentication stays in
	// the existing agent configuration or environment, never process arguments.
	cmd.Stderr = io.Discard

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, errors.New("cannot read ngrok startup output")
	}

	if err := cmd.Start(); err != nil {
		cancel()

		_ = stdout.Close()

		return nil, errors.New("cannot start ngrok; install the CLI or configure its executable path")
	}

	session := &Session{cancel: cancel, done: make(chan struct{})}
	ready := make(chan announcement, 1)
	scanned := make(chan struct{})

	var scanErr error

	go func() {
		defer close(scanned)

		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 4096), 1<<20)

		announced := false

		for scanner.Scan() {
			var event struct {
				Message string `json:"msg"`
				URL     string `json:"url"`
				Address string `json:"addr"`
			}
			if json.Unmarshal(scanner.Bytes(), &event) != nil || event.Message != "started tunnel" || announced {
				continue
			}

			announced = true

			if event.Address != target || !validOrigin(event.URL) {
				ready <- announcement{err: errors.New("ngrok announced an unexpected target or non-HTTPS origin")}
				continue
			}

			ready <- announcement{url: event.URL}
		}

		if scanner.Err() != nil && processCtx.Err() == nil {
			scanErr = errors.New("cannot read ngrok lifecycle output")

			cancel()
		}

		if !announced {
			ready <- announcement{err: errors.New("ngrok did not publish an HTTPS endpoint; check its configuration and account")}
		}
	}()
	go func() {
		err := cmd.Wait()

		<-scanned

		switch {
		case ctx.Err() != nil:
		case scanErr != nil:
			session.err = scanErr
		case processCtx.Err() != nil:
		case err != nil:
			session.err = fmt.Errorf("ngrok exited; check agent configuration, authentication, and endpoint limits: %w", err)
		default:
			session.err = errors.New("ngrok stopped unexpectedly")
		}

		close(session.done)
	}()

	timer := time.NewTimer(config.StartupTimeout)
	defer timer.Stop()

	select {
	case value := <-ready:
		if err := ctx.Err(); err != nil {
			_ = session.Close()
			return nil, err
		}

		if value.err != nil {
			_ = session.Close()
			return nil, value.err
		}

		session.url = value.url
		// An endpoint announcement from an already-dead process is not readiness.
		select {
		case <-session.done:
			_ = session.Close()
			return nil, errors.New("ngrok stopped during startup")
		default:
		}

		return session, nil
	case <-session.done:
		_ = session.Close()

		if err := ctx.Err(); err != nil {
			return nil, err
		}

		return nil, session.err
	case <-ctx.Done():
		_ = session.Close()
		return nil, ctx.Err()
	case <-timer.C:
		_ = session.Close()
		return nil, errors.New("ngrok startup timed out; check agent configuration and connectivity")
	}
}

func validOrigin(value string) bool {
	u, err := url.Parse(value)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Path == "" && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

func (s *Session) URL() string { return s.url }

func (s *Session) Wait() error {
	<-s.done
	return s.err
}

func (s *Session) Close() error {
	s.cancel()
	<-s.done

	return nil
}
