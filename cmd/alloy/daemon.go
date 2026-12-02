package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"alloy/internal/localstate"

	"github.com/gofrs/flock"
)

func randomSuffix() string { return rand.Text()[:8] }

func start(ctx context.Context, root, name string) error {
	if control(ctx, root, name, "GET", "/status", nil) == nil {
		return nil
	}

	dir, err := localstate.Directory(root, name)
	if err != nil {
		return err
	}

	executable, err := os.Executable()
	if err != nil {
		return err
	}

	log, err := os.OpenFile(filepath.Join(dir, "server.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer log.Close()

	cmd := exec.Command(executable, "_serve", name)

	cmd.Env = append(os.Environ(), "ALLOY_HOME="+root)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = log, log
	detach(cmd)

	if err := cmd.Start(); err != nil {
		return err
	}
	// Reap the child while this invocation lives. Its independent session and
	// redirected stdio let it survive the CLI process exiting.
	done := make(chan error, 1)

	go func() { done <- cmd.Wait() }()

	ready, exited := false, false

	defer func() {
		if !ready && !exited {
			// This is the process we just spawned, never a PID loaded from disk.
			_ = cmd.Process.Kill()

			<-done
		}
	}()

	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()

	for {
		select {
		case err := <-done:
			exited = true
			return fmt.Errorf("server exited during startup (%v); inspect %s", err, filepath.Join(dir, "server.log"))
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return fmt.Errorf("server startup timed out; inspect %s", filepath.Join(dir, "server.log"))
		case <-ticker.C:
			if control(ctx, root, name, "GET", "/status", nil) == nil {
				ready = true
				return nil
			}
		}
	}
}

func stop(ctx context.Context, root, name string) error {
	dir, err := localstate.Directory(root, name)
	if err != nil {
		return err
	}

	if control(ctx, root, name, "GET", "/status", nil) != nil {
		// Never signal a PID from stale disk state: it could belong to another process.
		l := flock.New(filepath.Join(dir, "daemon.lock"))

		ok, err := l.TryLock()
		if err != nil {
			return err
		}

		if !ok {
			return errors.New("server control is unreachable but its daemon lock is held; inspect server.log")
		}

		return l.Unlock()
	}

	if err := control(ctx, root, name, "POST", "/stop", nil); err != nil {
		return err
	}

	l := flock.New(filepath.Join(dir, "daemon.lock"))

	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()

	for {
		ok, err := l.TryLock()
		if err != nil {
			return err
		}

		if ok {
			return l.Unlock()
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return errors.New("server did not stop within 10 seconds")
		case <-ticker.C:
		}
	}
}

func control(ctx context.Context, root, name, method, path string, value any) error {
	binding, err := localstate.Read(root, name)
	if err != nil {
		return err
	}

	u, err := url.Parse(binding.ControlURL)
	if err != nil || u.Scheme != "http" || net.ParseIP(u.Hostname()) == nil || !net.ParseIP(u.Hostname()).IsLoopback() || u.Port() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return errors.New("invalid local control endpoint")
	}

	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, method, binding.ControlURL+path, nil)
	if err != nil {
		return err
	}

	req.Header.Set("Authorization", "Bearer "+binding.Token)

	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()

	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("control redirects are forbidden") }}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("server control returned %s", resp.Status)
	}

	if value != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(value)
	}

	return nil
}

type nodeView struct {
	Name        string `json:"name"`
	ConnectedAt string `json:"connected_at"`
}

func serve(ctx context.Context, root, name string) error {
	if err := supportedOS(); err != nil {
		return err
	}

	if err := privateDirectory(root); err != nil {
		return err
	}

	cfg, err := readConfig(root, name)
	if err != nil {
		return err
	}

	dir, err := localstate.Directory(root, name)
	if err != nil {
		return err
	}

	l := flock.New(filepath.Join(dir, "daemon.lock"))

	locked, err := l.TryLock()
	if err != nil {
		return err
	}

	if !locked {
		return errors.New("server is already running")
	}

	defer l.Unlock()

	srv, err := compose(cfg)
	if err != nil {
		return err
	}

	if err := srv.SetEventStorePath(filepath.Join(dir, "events.sqlite")); err != nil {
		return err
	}

	token := rand.Text() + rand.Text()
	if err := srv.EnableLocalAccess(token); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan error, 1)

	go func() { done <- srv.Run(ctx) }()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return <-done
	case <-srv.Ready():
	}

	sdkExited := false

	defer func() {
		cancel()

		if !sdkExited {
			<-done
		}
	}()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()

	stopping := make(chan struct{})

	var once sync.Once

	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(serverView{Name: name, Directory: dir, Live: true})
	})
	mux.HandleFunc("GET /nodes", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(srv.ConnectedNodes()) })
	mux.HandleFunc("POST /stop", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		once.Do(func() { close(stopping) })
	})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
	httpServer := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
	controlDone := make(chan error, 1)

	go func() { controlDone <- httpServer.Serve(listener) }()

	controlExited := false

	defer func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer shutdownCancel()

		_ = httpServer.Shutdown(shutdownCtx)
		_ = httpServer.Close()

		if !controlExited {
			<-controlDone
		}
	}()

	binding := localstate.Binding{URL: "http://" + srv.Addr(), ControlURL: "http://" + listener.Addr().String(), Token: token}

	if err := localstate.WriteJSON(filepath.Join(dir, "runtime.json"), binding); err != nil {
		return err
	}
	defer os.Remove(filepath.Join(dir, "runtime.json"))

	select {
	case <-ctx.Done():
		return nil
	case <-stopping:
		return nil
	case err := <-done:
		sdkExited = true
		return err
	case err := <-controlDone:
		controlExited = true
		return err
	}
}
