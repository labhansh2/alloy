package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"alloy/internal/credentialstore"
	"alloy/internal/nodesession"

	"github.com/gofrs/flock"
)

// nodeProcess records a CLI-owned launch, not a verified SDK identity or health
// check. Its PID is informational only: presence is established by the launcher's
// held file lease, never by probing or signaling a potentially reused PID.
type nodeProcess struct {
	Name        string    `json:"name"`
	Server      string    `json:"server"`
	Account     string    `json:"account"`
	Directory   string    `json:"directory"`
	PID         int       `json:"pid"`
	LauncherPID int       `json:"launcher_pid"`
	StartedAt   time.Time `json:"started_at"`
}

func nodeProcessDirectory(root string, create bool) (string, error) {
	dir := filepath.Join(root, ".node-runs")
	if create {
		if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}

	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}

	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("node process directory must be private (0700), not a symlink")
	}

	return dir, nil
}

func (a *app) runTrackedNode(ctx context.Context, cfg config, name, project string, cmd *exec.Cmd) error {
	dir, err := nodeProcessDirectory(a.root, true)
	if err != nil {
		return err
	}

	f, err := os.CreateTemp(dir, "run-*.json")
	if err != nil {
		return err
	}

	path := f.Name()
	defer os.Remove(path)
	defer f.Close()

	lease := flock.New(path)
	if err := lease.Lock(); err != nil {
		return err
	}
	defer lease.Unlock()

	return runForegroundObserved(ctx, cmd, func() error {
		process := nodeProcess{Name: name, Server: cfg.Name, Account: cfg.Account, Directory: project, PID: cmd.Process.Pid, LauncherPID: os.Getpid(), StartedAt: time.Now().UTC()}
		// Do not atomically replace this file: the lease must protect the same
		// inode that readers inspect. The record becomes visible after Start.
		if err := json.NewEncoder(f).Encode(process); err != nil {
			return err
		}

		return f.Sync()
	})
}

func trackedNodeProcesses(root string, cfg config) ([]nodeProcess, error) {
	dir, err := nodeProcessDirectory(root, false)
	if errors.Is(err, os.ErrNotExist) {
		return []nodeProcess{}, nil
	}

	if err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	result := []nodeProcess{}

	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "run-") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}

		path := filepath.Join(dir, entry.Name())

		data, err := credentialstore.ReadPrivateFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}

		if err != nil {
			return nil, err
		}
		// Use a read-only lease probe so listing never recreates removed files.
		lease := flock.New(path, flock.SetFlag(os.O_RDONLY))

		available, err := lease.TryLock()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}

		if err != nil {
			return nil, err
		}

		if available {
			_ = lease.Unlock()
			continue
		}

		_ = lease.Close()
		// A concurrent launch may still be writing its record. Treat it as not
		// yet observed; a later snapshot will include the complete record.
		var process nodeProcess
		if json.Unmarshal(data, &process) != nil {
			continue
		}

		if process.Server != cfg.Name || process.Account != cfg.Account {
			continue
		}

		if nodesession.ValidateName(process.Name) != nil || !filepath.IsAbs(process.Directory) || process.PID <= 0 || process.LauncherPID <= 0 || process.StartedAt.IsZero() {
			return nil, fmt.Errorf("invalid node process record %s", path)
		}

		result = append(result, process)
	}

	sort.Slice(result, func(i, j int) bool { return result[i].StartedAt.Before(result[j].StartedAt) })

	return result, nil
}
