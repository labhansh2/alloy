package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"alloy/internal/credentialstore"
	"alloy/internal/localstate"
)

type installation struct {
	Version       int    `json:"version"`
	Server        string `json:"server"`
	Account       string `json:"account"`
	Executable    string `json:"executable"`
	Generation    string `json:"generation"`
	ServiceFile   string `json:"service_file"`
	ServiceDigest string `json:"service_digest"`
}

type installationView struct {
	Installed         bool     `json:"installed"`
	Server            string   `json:"server,omitempty"`
	Manager           string   `json:"manager,omitempty"`
	ServiceFile       string   `json:"service_file,omitempty"`
	Executable        string   `json:"executable,omitempty"`
	ServiceActive     bool     `json:"service_active"`
	SupervisorRunning bool     `json:"supervisor_running"`
	Live              bool     `json:"live"`
	ExplicitlyStopped bool     `json:"explicitly_stopped"`
	Logs              string   `json:"logs,omitempty"`
	Providers         []string `json:"providers,omitempty"`
	HarnessProfiles   []string `json:"harness_profiles,omitempty"`
	NextSteps         []string `json:"next_steps,omitempty"`
}

func readInstallation(root string) (installation, error) {
	var installed installation
	if info, err := os.Lstat(root); err != nil {
		return installed, err
	} else if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return installed, errors.New("alloy root must be private and not a symlink")
	}

	if err := readPrivateJSON(filepath.Join(root, "installation.json"), &installed); err != nil {
		return installed, err
	}

	if installed.Version != 1 || localstate.ValidateName(installed.Server) != nil || !entryName(installed.Account) || !entryName(installed.Generation) || !filepath.IsAbs(installed.Executable) || !filepath.IsAbs(installed.ServiceFile) || len(installed.ServiceDigest) != 64 {
		return installed, errors.New("invalid installation metadata")
	}

	return installed, nil
}

type installOptions struct {
	Server string
	Fresh  bool
}

func parseInstallArgs(args []string) (installOptions, error) {
	var options installOptions

	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--fresh" && !options.Fresh:
			options.Fresh = true
		case args[i] == "--server" && options.Server == "" && i+1 < len(args) && localstate.ValidateName(args[i+1]) == nil:
			i++
			options.Server = args[i]
		default:
			return installOptions{}, cliFailure("invalid_arguments", "usage: alloy install [--fresh] [--server <existing-server>] [--json]")
		}
	}

	return options, nil
}

func (a *app) installDefault(ctx context.Context, selected string) (config, error) {
	installed, err := readInstallation(a.root)
	if err == nil {
		if selected != "" && selected != installed.Server {
			return config{}, errors.New("another default server is installed; run alloy service remove before selecting another")
		}

		cfg, err := recoveryConfig(a.root, installed.Server)
		if err == nil && cfg.Account != installed.Account {
			return config{}, errors.New("installed server identity changed; remove its startup service before reinstalling")
		}

		return cfg, err
	}

	if !errors.Is(err, os.ErrNotExist) {
		return config{}, err
	}

	if selected != "" {
		return recoveryConfig(a.root, selected)
	}

	all, err := configs(a.root)
	if err != nil {
		return config{}, err
	}

	if len(all) > 1 {
		return config{}, cliFailure("server_selection_required", "several servers exist; run alloy install --server <name>")
	}

	if len(all) == 1 {
		return recoveryConfig(a.root, all[0].Name)
	}

	if err := a.create(ctx, createOptions{Name: "default"}, false); err != nil {
		return config{}, err
	}

	return readConfig(a.root, "default")
}

func (a *app) install(ctx context.Context, options installOptions) error {
	if os.Geteuid() == 0 {
		return errors.New("install Alloy as your normal user, not with sudo")
	}

	executable, err := os.Executable()
	if err != nil {
		return err
	}

	manager, err := newServiceManager(a.root, executable, "default", a.managerRun)
	if err != nil {
		return err
	}

	if err := manager.probe(ctx); err != nil {
		return fmt.Errorf("startup service unavailable: %w; run installation from a signed-in macOS session or a Linux systemd user session", err)
	}

	if err := privateDirectory(a.root); err != nil {
		return err
	}

	l, err := lock(filepath.Join(a.root, "install.lock"))
	if err != nil {
		return err
	}
	defer l.Close()

	if !a.json {
		fmt.Fprintln(a.out, "Configuring Alloy's default local server...")
	}

	cfg, err := a.installDefault(ctx, options.Server)
	if err != nil {
		return err
	}

	manager, err = newServiceManager(a.root, executable, cfg.Name, a.managerRun)
	if err != nil {
		return err
	}

	expectedDigest := ""

	prior, err := readInstallation(a.root)
	if err == nil {
		if prior.ServiceFile != manager.spec.Path {
			return errors.New("startup service location changed; run alloy service remove before reinstalling")
		}

		expectedDigest = prior.ServiceDigest
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	previousFile, previousErr := credentialstore.ReadPrivateFile(manager.spec.Path)
	if previousErr != nil && !errors.Is(previousErr, os.ErrNotExist) {
		return previousErr
	}

	if previousErr == nil && !options.Fresh && serviceDigest(previousFile) != expectedDigest {
		return errors.New("startup service file already exists or was edited; preserve/move it or use alloy install --fresh to replace it")
	}

	installed := installation{Version: 1, Server: cfg.Name, Account: cfg.Account, Executable: executable, Generation: rand.Text(), ServiceFile: manager.spec.Path, ServiceDigest: serviceDigest(manager.spec.Contents)}

	if err := manager.write(); err != nil {
		return err
	}

	if err := localstate.WriteJSON(filepath.Join(a.root, "installation.json"), installed); err != nil {
		var restoreErr error
		if previousErr == nil {
			restoreErr = credentialstore.WritePrivateFile(manager.spec.Path, previousFile)
		} else {
			restoreErr = os.Remove(manager.spec.Path)
		}

		return errors.Join(err, restoreErr)
	}

	if !a.json {
		fmt.Fprintf(a.out, "Registering %s startup service...\n", manager.spec.Manager)
	}

	if err := manager.load(ctx); err != nil {
		return fmt.Errorf("server configuration was retained, but startup service activation failed: %w; inspect alloy service status and %s", err, manager.logs(a.root))
	}

	if !manager.active(ctx) {
		return errors.New("startup service did not become active; inspect alloy service status for startup logs")
	}

	stopped, err := explicitlyStopped(a.root, cfg.Name)
	if err != nil {
		return err
	}

	if err := waitInstalledServer(ctx, a.root, installed, stopped); err != nil {
		return err
	}

	view := installationView{Installed: true, Server: cfg.Name, Manager: manager.spec.Manager, ServiceFile: manager.spec.Path, Executable: executable, ServiceActive: true, SupervisorRunning: true, Live: !stopped, ExplicitlyStopped: stopped}

	view.Logs = manager.logs(a.root)
	for _, resource := range resourceCatalog(cfg, false).Providers {
		view.Providers = append(view.Providers, resource.Name)
	}

	view.HarnessProfiles = sortedKeys(cfg.HarnessProfiles)
	view.NextSteps = []string{"alloy login --server " + cfg.Name, "alloy service status"}
	a.kind = "installation.result"

	return a.output(view, func() {
		fmt.Fprintf(a.out, "Alloy installed: %s\nDefault server: %s\n", executable, cfg.Name)

		if stopped {
			fmt.Fprintf(a.out, "Server remains explicitly stopped. Run %s start to resume.\n", serverCLI(cfg.Name))
		} else {
			fmt.Fprintln(a.out, "Server is running; startup persistence and crash recovery are enabled.")
		}

		fmt.Fprintf(a.out, "Startup service: %s\nProviders: %s\nHarness profiles: %s\n", manager.spec.Path, strings.Join(view.Providers, ", "), strings.Join(view.HarnessProfiles, ", "))
		fmt.Fprintln(a.out, "No upstream login was initiated. Run alloy login to choose what to configure.")
		fmt.Fprintln(a.out, "Use alloy service status to inspect startup service health.")
	})
}

func waitInstalledServer(ctx context.Context, root string, installed installation, stopped bool) error {
	deadline, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		if supervisorRunning(root, installed) && (stopped || control(deadline, root, installed.Server, "GET", "/status", nil) == nil) {
			return nil
		}

		select {
		case <-deadline.Done():
			return errors.New("startup service registered but supervisor/server is not ready; inspect alloy service status for startup logs")
		case <-ticker.C:
		}
	}
}

func (a *app) service(ctx context.Context, action string) error {
	installed, err := readInstallation(a.root)
	if errors.Is(err, os.ErrNotExist) && action == "status" {
		a.kind = "installation.status"
		return a.output(installationView{}, func() { fmt.Fprintln(a.out, "No startup service installed. Run alloy install.") })
	}

	if err != nil {
		return err
	}

	manager, err := newServiceManager(a.root, installed.Executable, installed.Server, a.managerRun)
	if err != nil {
		return err
	}

	manager.spec.Path = installed.ServiceFile
	if action == "remove" {
		return a.removeService(ctx, installed, manager)
	}

	stopped, err := explicitlyStopped(a.root, installed.Server)
	if err != nil {
		return err
	}

	view := installationView{Installed: true, Server: installed.Server, Manager: manager.spec.Manager, ServiceFile: manager.spec.Path, Executable: installed.Executable, ServiceActive: manager.active(ctx), SupervisorRunning: supervisorRunning(a.root, installed), Live: control(ctx, a.root, installed.Server, "GET", "/status", nil) == nil, ExplicitlyStopped: stopped}
	view.Logs = manager.logs(a.root)
	a.kind = "installation.status"

	return a.output(view, func() {
		fmt.Fprintf(a.out, "Default server: %s\nStartup manager: %s\nStartup service active: %t\nSupervisor running: %t\nServer running: %t\nExplicitly stopped: %t\nService file: %s\nSupervisor logs: %s\n", view.Server, view.Manager, view.ServiceActive, view.SupervisorRunning, view.Live, view.ExplicitlyStopped, view.ServiceFile, view.Logs)
	})
}

func (a *app) removeService(ctx context.Context, installed installation, manager serviceManager) error {
	l, err := lock(filepath.Join(a.root, "install.lock"))
	if err != nil {
		return err
	}
	defer l.Close()

	current, err := readInstallation(a.root)
	if err != nil {
		return err
	}

	if current.Generation != installed.Generation {
		return errors.New("installation changed while waiting; retry service removal")
	}

	if err := manager.checkFile(installed.ServiceDigest); err != nil {
		return err
	}

	dir, err := localstate.Directory(a.root, installed.Server)
	if err != nil {
		return err
	}

	operation, err := operationLease(ctx, dir)
	if err != nil {
		return err
	}

	account, err := serverAccount(a.root, installed.Server)
	if err != nil || account != installed.Account {
		_ = operation.Close()
		return errors.New("installed server identity is unavailable or changed; refusing to stop a replacement server")
	}

	stopErr := stopExplicitly(ctx, a.root, installed.Server)
	_ = operation.Close()

	if stopErr != nil {
		return stopErr
	}

	if err := manager.unload(ctx); err != nil {
		return err
	}

	if err := os.Remove(manager.spec.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if manager.spec.Manager == "systemd" {
		if err := manager.run(ctx, "systemctl", "--user", "daemon-reload"); err != nil {
			return err
		}
	}

	if err := os.Remove(filepath.Join(a.root, "installation.json")); err != nil {
		return err
	}

	a.kind = "installation.remove"

	return a.output(map[string]bool{"removed": true}, func() {
		fmt.Fprintln(a.out, "Startup service removed; server stopped. Configuration, credentials, and binary retained.")
	})
}
