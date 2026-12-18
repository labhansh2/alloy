package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"alloy/harness/opencode"
	"alloy/node"
	"alloy/provider"
)

func TestEmbeddedWorkflow(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires private Unix discovery files and Unix process signals")
	}

	binary := filepath.Join(t.TempDir(), "briefing")

	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build workflow: %v\n%s", err, output)
	}

	for _, stop := range []struct {
		name   string
		signal os.Signal
	}{
		{"graceful", syscall.SIGTERM},
		{"crash", os.Kill},
	} {
		t.Run(stop.name, func(t *testing.T) {
			testWorkflow(t, binary, stop.signal)
		})
	}
}

func testWorkflow(t *testing.T, binary string, stop os.Signal) {
	t.Helper()

	home := t.TempDir()
	root := filepath.Join(home, ".alloy")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("ALLOY_HOME", root)

	var upstreamCalls atomic.Int32

	handler := demoUpstream()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		handler.ServeHTTP(w, r)
	}))
	defer upstream.Close()

	command := func(ctx context.Context, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Dir = home
		// No Alloy CLI, project files, external secrets or inherited discovery.
		cmd.Env = []string{"HOME=" + home, "XDG_CONFIG_HOME=" + os.Getenv("XDG_CONFIG_HOME"), "ALLOY_HOME=" + root, "PATH="}

		return cmd
	}
	invoke := func(args ...string) (string, error) {
		t.Helper()

		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()

		output, err := command(ctx, args...).CombinedOutput()

		return strings.TrimSpace(string(output)), err
	}
	run := func(args ...string) string {
		t.Helper()

		output, err := invoke(args...)
		if err != nil {
			t.Fatalf("%s: %v\n%s", args[0], err, output)
		}

		return output
	}

	if got := run("status", upstream.URL); got != "setup_required" {
		t.Fatalf("initial status = %q", got)
	}

	serve := func() *child {
		t.Helper()

		server := startChild(t, command(t.Context(), "serve", upstream.URL))
		if got := server.line(t); got != "ready" {
			t.Fatalf("expected server readiness, got %q", got)
		}

		return server
	}
	checkGateways := func() {
		t.Helper()

		if got := run("check"); got != "http: daily report\nprovider: morning summary\nmcp: meeting at nine" {
			t.Fatalf("gateway results: %q", got)
		}
	}

	first := serve()

	if output, err := invoke("check"); err == nil || !strings.Contains(output, "read report: HTTP") {
		t.Fatalf("expected report gateway to reject use before setup: %v, %q", err, output)
	}

	run("setup", upstream.URL)

	if got := run("status", upstream.URL); got != "ready" {
		t.Fatalf("status after explicit setup = %q", got)
	}

	if got := upstreamCalls.Load(); got != 0 {
		t.Fatalf("unconfigured gateway or offline status/setup made %d upstream requests", got)
	}

	checkGateways()

	before := resolveProvider(t)
	checkProfile(t, run("profile"), before)

	output, err := invoke("serve", upstream.URL)
	if err == nil || !strings.Contains(output, "local server name already reserved") {
		t.Fatalf("competing publisher: %v, %q", err, output)
	}

	// Enroll just the durable inbox, then let that worker process exit before
	// a different process publishes. No receiver runs until after restart.
	if got := run("subscribe"); got != "inbox created" {
		t.Fatalf("subscribe: %q", got)
	}

	id := run("publish", "prepare the morning briefing")
	if id == "" {
		t.Fatal("missing durable publish receipt")
	}

	first.stop(t, stop)

	if _, err := node.New(node.Config{Name: "probe", ServerName: serverName}); err == nil {
		t.Fatal("discovery accepted a stopped server")
	}

	second := serve()

	checkGateways()

	after := resolveProvider(t)
	if before.Token() == after.Token() {
		t.Fatal("same-user credential was reused")
	}

	gateway, err := url.Parse(after.BaseURL())
	if err != nil {
		t.Fatal(err)
	}

	stale, err := node.New(node.Config{Name: "probe", ServerURL: gateway.Scheme + "://" + gateway.Host, ClientToken: before.Token()})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := stale.Provider(t.Context(), "summarizer"); err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("expected HTTP 401 for the previous credential, got %v", err)
	}

	worker := startChild(t, command(t.Context(), "receive"))
	if got, want := worker.line(t), "received "+id+` from briefing-publish: "prepare the morning briefing"`; got != want {
		t.Fatalf("delivery: got %q, want %q", got, want)
	}

	worker.stop(t, syscall.SIGTERM)
	second.stop(t, syscall.SIGTERM)

	if _, err := os.Stat(filepath.Join(root, "locations.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected no CLI project registry, got %v", err)
	}
}

func resolveProvider(t *testing.T) provider.Connection {
	t.Helper()

	n, err := node.New(node.Config{Name: "probe", ServerName: serverName})
	if err != nil {
		t.Fatal(err)
	}

	connection, err := n.Provider(t.Context(), "summarizer")
	if err != nil {
		t.Fatal(err)
	}

	return connection
}

func checkProfile(t *testing.T, output string, provider provider.Connection) {
	t.Helper()

	var config struct {
		Model     string
		Providers map[string]struct {
			Env      []string
			Settings map[string]string
		}
		MCP struct {
			Servers map[string]struct {
				URL     string
				Headers map[string]string
			}
		}
	}
	if err := json.Unmarshal([]byte(output), &config); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(output, provider.Token()) || strings.Contains(output, demoKey) {
		t.Fatal("profile exposed credentials")
	}

	settings, notes := config.Providers["alloy"], config.MCP.Servers["notes"]
	if config.Model != "alloy/briefing-demo" || settings.Settings["baseURL"] != provider.BaseURL() ||
		len(settings.Env) != 1 || settings.Env[0] != opencode.TokenEnv ||
		notes.URL == "" || notes.Headers["Authorization"] != "Bearer {env:"+opencode.TokenEnv+"}" {
		t.Fatalf("profile omitted native gateway settings or token references; expected provider %q, got %s", provider.BaseURL(), output)
	}
}

// Only readiness/the first delivery is needed. os/exec drains stdout into
// this writer until the child exits, without blocking on later lines.
type firstLine struct {
	data []byte
	line chan string
}

func (w *firstLine) Write(p []byte) (int, error) {
	if w.line == nil {
		return len(p), nil
	}

	chunk, _, found := bytes.Cut(p, []byte("\n"))

	w.data = append(w.data, chunk...)
	if found {
		w.line <- string(w.data)

		w.line, w.data = nil, nil
	}

	return len(p), nil
}

type child struct {
	cmd    *exec.Cmd
	stdout <-chan string
	stderr bytes.Buffer
	done   chan struct{}
	err    error
}

func startChild(t *testing.T, cmd *exec.Cmd) *child {
	t.Helper()

	line := make(chan string, 1)
	p := &child{cmd: cmd, stdout: line, done: make(chan struct{})}

	cmd.Stdout, cmd.Stderr = &firstLine{line: line}, &p.stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	go func() {
		p.err = cmd.Wait()
		close(p.done)
	}()

	t.Cleanup(func() {
		_ = p.cmd.Process.Kill()
		<-p.done
	})

	return p
}

func (p *child) line(t *testing.T) string {
	t.Helper()

	select {
	case line := <-p.stdout:
		return line
	case <-p.done:
		t.Fatalf("child %s exited before expected output: %v\n%s", p.cmd.Args[1], p.err, &p.stderr)
	case <-time.After(15 * time.Second):
		t.Fatalf("child %s produced no output", p.cmd.Args[1])
	}

	return ""
}

func (p *child) stop(t *testing.T, signal os.Signal) {
	t.Helper()

	if err := p.cmd.Process.Signal(signal); err != nil {
		t.Fatal(err)
	}

	select {
	case <-p.done:
	case <-time.After(15 * time.Second):
		t.Fatalf("child %s did not stop", p.cmd.Args[1])
	}

	if signal == os.Kill {
		status, ok := p.cmd.ProcessState.Sys().(syscall.WaitStatus)
		if !ok || status.Signal() != syscall.SIGKILL {
			t.Fatalf("expected killed child, got %v", p.err)
		}
	} else if p.err != nil {
		t.Fatalf("graceful stop: %v\n%s", p.err, &p.stderr)
	}
}
