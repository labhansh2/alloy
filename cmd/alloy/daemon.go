package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"alloy/internal/credentialstore"
	"alloy/internal/localstate"
	"alloy/internal/serverdefinition"
	"alloy/server"

	"github.com/gofrs/flock"
)

func randomSuffix() string { return rand.Text()[:8] }

func start(ctx context.Context, root, name string) error {
	cfg, err := readConfig(root, name)
	if err != nil {
		return err
	}

	if _, err := compose(cfg); err != nil {
		return err
	}

	if err := setExplicitStop(root, name, false); err != nil {
		return err
	}

	return startConfig(ctx, root, cfg)
}

func startConfig(ctx context.Context, root string, cfg config) error {
	name := cfg.Name
	if _, err := compose(cfg); err != nil {
		return err
	}

	if control(ctx, root, name, "GET", "/status", nil) == nil {
		return nil
	}

	if err := rememberAuth(root, cfg); err != nil {
		return err
	}

	dir, err := localstate.Directory(root, name)
	if err != nil {
		return err
	}

	// Pin the validated candidate. A manual edit racing startup must not change
	// what the child applies after the previous daemon has already stopped.
	if err := localstate.WriteJSON(filepath.Join(dir, "launch.json"), cfg.Definition); err != nil {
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
	return controlValue(ctx, root, name, method, path, nil, value)
}

type nodeView struct {
	Name        string `json:"name"`
	ConnectedAt string `json:"connected_at"`
}

func serve(ctx context.Context, root, name string) (result error) {
	if err := supportedOS(); err != nil {
		return err
	}

	if err := privateDirectory(root); err != nil {
		return err
	}

	cfg, err := readConfigFile(root, name, "launch.json")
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

	if err := localstate.CheckDirectory(dir); err != nil {
		return err
	}

	srv, err := composeWithOptions(cfg, []server.Option{server.WithAccess(server.SameUser())})
	if err != nil {
		return err
	}

	if err := rememberAuth(root, cfg); err != nil {
		return err
	}

	if err := srv.SetEventStorePath(filepath.Join(dir, "events.sqlite")); err != nil {
		return err
	}

	// Stop management and its setup workers before closing the resource server.
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()

	done := make(chan error, 1)

	go func() { done <- srv.Run(runCtx) }()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		cancel()
		return <-done
	case <-srv.Ready():
	}

	sdkExited := false

	defer func() {
		cancel()

		if !sdkExited {
			result = errors.Join(result, <-done)
		}
	}()

	if ctx.Err() != nil {
		return nil
	}

	// Only administer the publication from this Run. A successor can reuse
	// both the alias and the address after an unexpected resource-server exit.
	resource, err := localstate.Read(root, name)
	if err != nil || resource.URL != "http://"+srv.Addr() || resource.Generation != srv.LocalGeneration() {
		return errors.New("resource server publication is no longer active")
	}

	if err := os.Remove(filepath.Join(dir, "runtime.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	controlToken := rand.Text() + rand.Text()
	if controlToken == resource.Token {
		return errors.New("control token conflicts with resource credential")
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()

	stopping := make(chan struct{})

	var once sync.Once

	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(serverView{Name: name, Directory: dir, Live: true, AppliedRevision: definitionRevision(cfg.Definition)})
	})
	mux.HandleFunc("GET /nodes", func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode(srv.ConnectedNodes()) })
	mux.HandleFunc("POST /stop", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		once.Do(func() { close(stopping) })
	})

	closeSetups := setupManagement(ctx, mux, srv, cfg)
	defer closeSetups()

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+controlToken)) != 1 {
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

		closeSetups()

		defer shutdownCancel()

		_ = httpServer.Shutdown(shutdownCtx)
		_ = httpServer.Close()

		if !controlExited {
			<-controlDone
		}
	}()

	if prior, err := credentialstore.ReadPrivateFile(filepath.Join(dir, "last-applied.json")); err == nil {
		var old serverdefinition.Definition
		if json.Unmarshal(prior, &old) != nil || old.SchemaVersion != serverdefinition.Version {
			return errors.New("last-applied snapshot is invalid or newer than this CLI; refusing to overwrite it")
		}

		if definitionRevision(old) != definitionRevision(cfg.Definition) {
			if err := localstate.WriteJSON(filepath.Join(dir, "previous-applied.json"), old); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if err := localstate.WriteJSON(filepath.Join(dir, "last-applied.json"), cfg.Definition); err != nil {
		return err
	}

	controlPath := filepath.Join(dir, "control.json")

	binding := localstate.Binding{Version: 1, URL: "http://" + listener.Addr().String(), Token: controlToken, Generation: resource.Generation}
	if err := localstate.WriteJSON(controlPath, binding); err != nil {
		return err
	}

	defer func() {
		// The daemon lock normally protects this path. A project directory
		// moved during shutdown may have a different daemon at the old path.
		current, err := localstate.ReadPrivateBinding(controlPath)
		if err == nil && current == binding {
			err = os.Remove(controlPath)
		}

		result = errors.Join(result, err)
	}()

	if ctx.Err() != nil {
		return nil
	}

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
