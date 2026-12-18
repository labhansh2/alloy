package main

import (
	"alloy/credentials"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"alloy/internal/localstate"
	serviceidentity "alloy/internal/service"

	"charm.land/huh/v2"
)

type deletion struct {
	Name      string `json:"name"`
	Directory string `json:"directory"`
	Deleted   bool   `json:"deleted"`
}

func (a *app) deleteServer(ctx context.Context, original config, confirmed bool) error {
	installed, installedErr := readInstallation(a.root)
	if installedErr == nil && installed.Server == original.Name {
		return errors.New("remove this server's startup service with alloy service remove before deleting it")
	}

	if installedErr != nil && !errors.Is(installedErr, os.ErrNotExist) {
		return installedErr
	}

	dir, err := localstate.Directory(a.root, original.Name)
	if err != nil {
		return err
	}

	result := deletion{Name: original.Name, Directory: dir}

	if !confirmed {
		if !a.interactive() {
			return errors.New("deletion requires confirmation; use --yes for noninteractive deletion")
		}

		if err := huh.NewConfirm().Title("Delete server " + original.Name + "?").Description("Permanently removes " + dir + ", event history, logs, and saved server credentials. Upstream tokens are not revoked.\nY: delete · Enter: keep").Affirmative("Delete").Negative("Keep").Value(&confirmed).Run(); err != nil {
			return err
		}
	}

	if !confirmed {
		return a.output(result, func() { fmt.Fprintln(a.out, "Deletion canceled.") })
	}

	rootLock, err := lock(filepath.Join(a.root, "cli.lock"))
	if err != nil {
		return err
	}
	defer rootLock.Unlock()

	operation, err := lock(filepath.Join(dir, "operation.lock"))
	if err != nil {
		return err
	}
	defer operation.Unlock()

	cfg, err := readConfig(a.root, original.Name)
	if err != nil {
		return err
	}

	currentDir, err := localstate.Directory(a.root, cfg.Name)
	if err != nil {
		return err
	}

	if cfg.Account != original.Account || currentDir != dir {
		return errors.New("server changed while awaiting confirmation; retry deletion")
	}

	if _, err := serverFiles(dir); err != nil {
		return err
	}

	if _, err := localstate.BindStorage(ctx, cfg.Name, cfg.Account); err != nil {
		return err
	}

	if err := stop(ctx, a.root, cfg.Name); err != nil {
		return err
	}
	// Remove saved accounts while the daemon is stopped, before dropping its
	// configuration. A credential-store failure leaves the server recoverable.
	if err := rememberAuth(a.root, cfg); err != nil {
		return err
	}

	cfg, err = readConfig(a.root, cfg.Name)
	if err != nil {
		return err
	}

	for _, id := range cfg.KnownAuth {
		store, err := credentials.NewStore(credentials.Namespace{Server: cfg.Account, Integration: serviceidentity.StorageIntegration(id), Account: "default"})
		if err != nil {
			return err
		}

		if err := credentials.Delete(ctx, store); err != nil {
			return err
		}
	}

	files, err := serverFiles(dir)
	if err != nil {
		return err
	}

	if err := localstate.WriteJSON(filepath.Join(a.root, "initialized.json"), true); err != nil {
		return err
	}
	// Never recursively delete: an unexpected file/directory added during this
	// operation is preserved, and removal of the now-nonempty directory fails.
	for _, name := range files {
		if name == "server.json" {
			continue
		}

		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return err
		}
	}

	if err := os.Remove(filepath.Join(dir, "server.json")); err != nil {
		return err
	}

	if err := os.Remove(dir); err != nil {
		return fmt.Errorf("server stopped but directory was not empty; preserved remaining files at %s: %w", dir, err)
	}

	locations, err := localstate.Locations(a.root)
	if err != nil {
		return err
	}

	if _, exists := locations[cfg.Name]; exists {
		delete(locations, cfg.Name)

		if err := localstate.WriteJSON(filepath.Join(a.root, "locations.json"), locations); err != nil {
			return err
		}
	}

	result.Deleted = true

	return a.output(result, func() { fmt.Fprintf(a.out, "Deleted %s (%s).\n", cfg.Name, dir) })
}

func serverFiles(dir string) ([]string, error) {
	allowed := map[string]bool{"server.json": true, "state.json": true, "launch.json": true, "last-applied.json": true, "previous-applied.json": true, ".gitignore": true, "control.json": true, "runtime.json": true, "server.log": true, "events.sqlite": true, "events.sqlite.lock": true, "events.sqlite-wal": true, "events.sqlite-shm": true, "events.sqlite-journal": true, "daemon.lock": true, "operation.lock": true, "lifecycle.json": true}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}

		if err != nil {
			return nil, err
		}

		if !allowed[entry.Name()] || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("refusing deletion: unexpected file %s; move it out first", filepath.Join(dir, entry.Name()))
		}

		files = append(files, entry.Name())
	}

	return files, nil
}
