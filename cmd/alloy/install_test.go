package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"alloy/internal/localstate"
	"github.com/gofrs/flock"
)

type fakeUserManager struct {
	root   string
	active bool
	calls  []string
	lease  *flock.Flock
}

func (m *fakeUserManager) run(_ context.Context, program string, args ...string) error {
	m.calls = append(m.calls, program+" "+strings.Join(args, " "))

	joined := strings.Join(args, " ")
	if program == "launchctl" {
		if args[0] == "print" && strings.Contains(args[1], "/dev.alloy.") && !m.active {
			return errors.New("not loaded")
		}

		if args[0] == "bootstrap" {
			m.active = true
		}

		if args[0] == "bootout" {
			m.active = false
		}
	} else {
		if strings.Contains(joined, "is-active") && !m.active {
			return errors.New("inactive")
		}

		if strings.Contains(joined, "restart") {
			m.active = true
		}

		if strings.Contains(joined, "disable") {
			m.active = false
		}
	}

	if (program == "launchctl" && args[0] == "bootout") || strings.Contains(joined, "disable") {
		if m.lease != nil {
			_ = m.lease.Close()
			m.lease = nil
		}
	}

	if (program == "launchctl" && args[0] == "bootstrap") || strings.Contains(joined, "restart") {
		if m.lease != nil {
			_ = m.lease.Close()
		}

		m.lease = flock.New(filepath.Join(m.root, "supervisor.lock"), flock.SetPermissions(0600))
		if err := m.lease.Lock(); err != nil {
			return err
		}

		installed, err := readInstallation(m.root)
		if err != nil {
			return err
		}

		return localstate.WriteJSON(filepath.Join(m.root, "supervisor.json"), supervisorReady{Generation: installed.Generation})
	}

	return nil
}

func TestInstallInitializesAndReportsWithoutLogin(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("per-user service installation refuses root")
	}

	root := testHome(t)
	manager := &fakeUserManager{root: root}

	var out bytes.Buffer

	a := &app{root: root, out: &out, managerRun: manager.run}
	if err := a.install(t.Context(), installOptions{}); err != nil {
		t.Fatal(err)
	}

	assertDefaultServer(t, root, "default")

	for _, expected := range []string{"Alloy installed:", "Server is running", "alloy login", "Startup service:"} {
		if !strings.Contains(out.String(), expected) {
			t.Fatal("missing installation information", out.String())
		}
	}

	installed, err := readInstallation(root)
	if err != nil || installed.Server != "default" {
		t.Fatal(installed, err)
	}

	out.Reset()

	a.json = true
	if err := a.install(t.Context(), installOptions{}); err != nil {
		t.Fatal(err)
	}

	var response struct {
		Data installationView `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &response); err != nil || !response.Data.SupervisorRunning || len(response.Data.Providers) != 3 || len(response.Data.HarnessProfiles) != 2 || len(response.Data.NextSteps) == 0 {
		t.Fatal("invalid structured installation result", out.String(), err)
	}

	a.json = false

	cfg, _ := readConfig(root, "default")
	identity := cfg.Account

	command(t, "default", "stop")

	before, _ := os.ReadFile(filepath.Join(root, "default", "server.json"))

	out.Reset()

	if err := a.install(t.Context(), installOptions{}); err != nil {
		t.Fatal(err)
	}

	after, _ := os.ReadFile(filepath.Join(root, "default", "server.json"))

	cfg, _ = readConfig(root, "default")
	if !bytes.Equal(before, after) || cfg.Account != identity || !strings.Contains(out.String(), "remains explicitly stopped") {
		t.Fatal("reinstall overwrote configuration or forgot explicit stop", out.String())
	}

	if err := a.service(t.Context(), "status"); err != nil {
		t.Fatal(err)
	}

	if err := a.service(t.Context(), "remove"); err != nil {
		t.Fatal(err)
	}

	if _, err := readInstallation(root); !os.IsNotExist(err) {
		t.Fatal("installation metadata retained", err)
	}

	if _, err := readConfig(root, "default"); err != nil {
		t.Fatal("service removal deleted server data", err)
	}
}

func TestInstallSelectsExplicitlyAndPreservesDefinitions(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("per-user service installation refuses root")
	}

	root := testHome(t)
	command(t, "create", "--clean", "--name", "one")
	command(t, "create", "--clean", "--name", "two")

	a := &app{root: root, out: &bytes.Buffer{}, managerRun: (&fakeUserManager{root: root}).run}
	if err := a.install(t.Context(), installOptions{}); err == nil {
		t.Fatal("silently selected one of several servers")
	}

	if err := a.install(t.Context(), installOptions{Server: "two"}); err != nil {
		t.Fatal(err)
	}

	cfg, _ := readConfig(root, "two")
	if len(cfg.Resources) != 0 {
		t.Fatal("installation seeded an existing clean server")
	}

	if err := a.install(t.Context(), installOptions{Server: "one"}); err == nil {
		t.Fatal("silently replaced installed default server")
	}

	if err := Run(t.Context(), []string{"two", "delete", "--yes"}, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("deleted a supervised server without removing service")
	}

	if err := a.service(t.Context(), "remove"); err != nil {
		t.Fatal(err)
	}
}

func TestInstallFailureDoesNotPretendStartupIsConfigured(t *testing.T) {
	root := testHome(t)

	a := &app{root: root, out: &bytes.Buffer{}, managerRun: func(context.Context, string, ...string) error { return errors.New("no user manager") }}
	if err := a.install(t.Context(), installOptions{}); err == nil {
		t.Fatal("claimed successful installation without a user manager")
	}

	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("failed preflight created server state", err)
	}

	for _, args := range [][]string{{"--bad"}, {"--server"}, {"--server", "../escape"}, {"--server", "one", "--server", "two"}, {"--fresh", "--fresh"}} {
		if _, err := parseInstallArgs(args); err == nil {
			t.Fatal("invalid install arguments accepted", args)
		}
	}
}

func TestFreshInstallReplacesStaleStartupService(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("per-user service installation refuses root")
	}

	root := testHome(t)
	command(t, "create", "--clean", "--name", "work")
	command(t, "work", "stop")

	before, err := readConfig(root, "work")
	if err != nil {
		t.Fatal(err)
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	manager := &fakeUserManager{root: root}

	service, err := newServiceManager(root, executable, "old", manager.run)
	if err != nil {
		t.Fatal(err)
	}

	if err := service.write(); err != nil {
		t.Fatal(err)
	}

	a := &app{root: root, out: &bytes.Buffer{}, managerRun: manager.run}
	if err := a.install(t.Context(), installOptions{Server: "work"}); err == nil {
		t.Fatal("ordinary install replaced a service without installation metadata")
	}

	options, err := parseInstallArgs([]string{"--server", "work", "--fresh"})
	if err != nil || options != (installOptions{Server: "work", Fresh: true}) {
		t.Fatal(options, err)
	}

	if err := a.install(t.Context(), options); err != nil {
		t.Fatal(err)
	}

	installed, err := readInstallation(root)
	if err != nil || installed.Server != "work" || installed.Account != before.Account || installed.ServiceFile != service.spec.Path {
		t.Fatal("fresh install did not preserve the server identity", err)
	}

	after, err := readConfig(root, "work")
	if err != nil || definitionRevision(after.Definition) != definitionRevision(before.Definition) {
		t.Fatal("fresh install changed the server definition", err)
	}

	stopped, err := explicitlyStopped(root, "work")
	if err != nil || !stopped {
		t.Fatal("fresh install lost the explicit stop", err)
	}

	payload, err := os.ReadFile(installed.ServiceFile)
	if err != nil || serviceDigest(payload) != installed.ServiceDigest || bytes.Equal(payload, service.spec.Contents) {
		t.Fatal("stale service was not replaced", err)
	}

	if err := a.service(t.Context(), "remove"); err != nil {
		t.Fatal(err)
	}
}

func TestServiceDefinitionsQuotePathsAndDoNotEmbedSecrets(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		spec, err := serviceDefinition(goos, "/home/user", "/home/user/space & <quote> % $ROOT", "/home/user/a \"quote\" % $BIN/alloy", "default", 501)
		if err != nil {
			t.Fatal(err)
		}

		if !strings.Contains(string(spec.Contents), "_supervise") || strings.Contains(string(spec.Contents), "TOKEN") || strings.Contains(string(spec.Contents), "API_KEY") {
			t.Fatal("invalid or secret-bearing service", string(spec.Contents))
		}

		if goos == "darwin" && (!bytes.Contains(spec.Contents, []byte("&amp;")) || !bytes.Contains(spec.Contents, []byte("&lt;quote&gt;"))) {
			t.Fatal("XML paths not escaped", string(spec.Contents))
		}

		if goos == "linux" && (!bytes.Contains(spec.Contents, []byte("%%")) || !bytes.Contains(spec.Contents, []byte("$$BIN"))) {
			t.Fatal("systemd expansion not escaped", string(spec.Contents))
		}
	}

	if _, err := serviceDefinition("darwin", "/home", "/home/root\nunsafe", "/bin/alloy", "default", 501); err == nil {
		t.Fatal("newline service injection accepted")
	}

	if _, err := serviceDefinition("linux", "/home", "/home/root", "/bin/alloy", "bad name", 501); err == nil {
		t.Fatal("server argument injection accepted")
	}

	if _, err := serviceDefinition("windows", "/home", "/home/root", "/bin/alloy", "default", 501); err == nil {
		t.Fatal("unsupported startup manager accepted")
	}
}

func TestServiceFilesNeverOverwriteUnrecognizedUserWork(t *testing.T) {
	manager := serviceManager{spec: serviceSpec{Path: filepath.Join(t.TempDir(), "alloy.service"), Contents: []byte("generated")}}
	if err := manager.write(); err != nil {
		t.Fatal(err)
	}

	if err := manager.checkFile(""); err == nil {
		t.Fatal("overwrote a service without installation ownership")
	}

	digest := serviceDigest(manager.spec.Contents)
	if err := manager.checkFile(digest); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(manager.spec.Path, []byte("user edited"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := manager.checkFile(digest); err == nil {
		t.Fatal("overwrote edited service file")
	}
}
