package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"alloy/internal/credentialstore"
	"alloy/internal/localstate"

	"github.com/gofrs/flock"
)

type lifecycleState struct {
	Version int  `json:"version"`
	Stopped bool `json:"explicitly_stopped"`
}

type supervisorReady struct {
	Generation string `json:"generation"`
}

func supervisorRunning(root string, installed installation) bool {
	var ready supervisorReady
	if readPrivateJSON(filepath.Join(root, "supervisor.json"), &ready) != nil || ready.Generation != installed.Generation {
		return false
	}

	l := flock.New(filepath.Join(root, "supervisor.lock"), flock.SetPermissions(0600))
	defer l.Close()

	ok, err := l.TryLock()

	return err == nil && !ok
}

func readPrivateJSON(path string, value any) error {
	data, err := credentialstore.ReadPrivateFile(path)
	if err != nil {
		return err
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(value); err != nil {
		return errors.New("invalid private lifecycle metadata")
	}

	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("invalid private lifecycle metadata")
	}

	return nil
}

func explicitlyStopped(root, name string) (bool, error) {
	dir, err := localstate.Directory(root, name)
	if err != nil {
		return false, err
	}

	var state lifecycleState
	if err := readPrivateJSON(filepath.Join(dir, "lifecycle.json"), &state); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}

		return false, err
	}

	if state.Version != 1 {
		return false, errors.New("unsupported lifecycle metadata version")
	}

	return state.Stopped, nil
}

// Callers serialize lifecycle intentions with the same operation lock as edits.
// Internal restart/stop primitives do not change an explicit user intention.
func setExplicitStop(root, name string, stopped bool) error {
	dir, err := localstate.Directory(root, name)
	if err != nil {
		return err
	}

	return localstate.WriteJSON(filepath.Join(dir, "lifecycle.json"), lifecycleState{Version: 1, Stopped: stopped})
}

func stopExplicitly(ctx context.Context, root, name string) error {
	if err := setExplicitStop(root, name, true); err != nil {
		return err
	}

	return stop(ctx, root, name)
}

// Recovery always uses the last accepted revision, not unaccepted manual edits.
// A missing snapshot is permitted only for a server which has never launched.
func recoveryConfig(root, name string) (config, error) {
	cfg, err := readConfigFile(root, name, "last-applied.json")
	if errors.Is(err, os.ErrNotExist) {
		dir, dirErr := localstate.Directory(root, name)
		if dirErr != nil {
			return config{}, dirErr
		}

		for _, filename := range []string{"launch.json", "previous-applied.json", "control.json", "runtime.json"} {
			if _, statErr := os.Lstat(filepath.Join(dir, filename)); statErr == nil {
				return config{}, errors.New("accepted snapshot is missing; refusing to activate unaccepted edits during recovery")
			} else if !errors.Is(statErr, os.ErrNotExist) {
				return config{}, statErr
			}
		}

		return readConfig(root, name)
	}

	return cfg, err
}

func serverAccount(root, name string) (string, error) {
	dir, err := localstate.Directory(root, name)
	if err != nil {
		return "", err
	}

	var state privateConfig
	if err := readPrivateJSON(filepath.Join(dir, "state.json"), &state); err != nil {
		return "", err
	}

	if state.Version != 1 || state.Name != name || !entryName(state.Account) {
		return "", errors.New("invalid private server identity")
	}

	return state.Account, nil
}

func operationLease(ctx context.Context, dir string) (*flock.Flock, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}

	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("server directory must be private and not a symlink")
	}

	l := flock.New(filepath.Join(dir, "operation.lock"), flock.SetPermissions(0600))

	ok, err := l.TryLockContext(ctx, 50*time.Millisecond)
	if err != nil || !ok {
		_ = l.Close()

		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		return nil, errors.New("cannot acquire server operation lock")
	}

	return l, nil
}

// superviseStep is synchronous. It cannot race an apply, setup, or explicit
// stop/start: all use operation.lock. No process is signalled by a saved PID.
func superviseStep(ctx context.Context, root string, installed installation) error {
	dir, err := localstate.Directory(root, installed.Server)
	if err != nil {
		return err
	}

	l, err := operationLease(ctx, dir)
	if err != nil {
		return err
	}
	defer l.Close()

	account, err := serverAccount(root, installed.Server)
	if err != nil {
		return err
	}

	if account != installed.Account {
		return errors.New("installed server identity changed; run alloy install again explicitly")
	}

	stopped, err := explicitlyStopped(root, installed.Server)
	if err != nil {
		return err
	}

	if stopped {
		return stop(ctx, root, installed.Server)
	}

	live, err := daemonRunning(ctx, root, installed.Server)
	if err != nil || live {
		return err
	}

	cfg, err := recoveryConfig(root, installed.Server)
	if err != nil {
		return err
	}

	return startConfig(ctx, root, cfg)
}

func supervise(ctx context.Context, root, name string, log io.Writer) error {
	installed, err := readInstallation(root)
	if err != nil {
		return err
	}

	if installed.Server != name {
		return errors.New("server is not the installed default")
	}

	dir, err := localstate.Directory(root, name)
	if err != nil {
		return err
	}
	// The lease is outside the server directory, so removing a server cannot
	// replace it while a previous supervisor still owns the same installation.
	lease := flock.New(filepath.Join(root, "supervisor.lock"), flock.SetPermissions(0600))
	defer lease.Close()

	leaseCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	ok, err := lease.TryLockContext(leaseCtx, 50*time.Millisecond)
	if err != nil || !ok {
		return errors.New("another Alloy supervisor owns this installation")
	}

	if err := os.Remove(filepath.Join(root, "supervisor.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	defer os.Remove(filepath.Join(root, "supervisor.json"))
	defer func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer shutdownCancel()

		l, err := operationLease(shutdownCtx, dir)
		if err == nil {
			defer l.Close()

			account, err := serverAccount(root, name)
			if err == nil && account == installed.Account {
				if err := stop(shutdownCtx, root, name); err != nil {
					fmt.Fprintln(log, "Supervisor shutdown:", safeText(err.Error()))
				}
			}
		}
	}()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	lastError := ""
	ready := false

	for {
		stepCtx, stepCancel := context.WithTimeout(ctx, 15*time.Second)
		err := superviseStep(stepCtx, root, installed)

		stepCancel()

		if ctx.Err() != nil {
			return nil
		}

		if err == nil && !ready {
			if writeErr := localstate.WriteJSON(filepath.Join(root, "supervisor.json"), supervisorReady{Generation: installed.Generation}); writeErr != nil {
				return writeErr
			}

			ready = true
		}

		message := ""
		if err != nil {
			message = safeText(err.Error())
		}

		if message != "" && message != lastError {
			fmt.Fprintln(log, "Server recovery pending:", message)
		}

		lastError = message

		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
