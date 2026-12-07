package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"alloy/internal/localstate"
	"alloy/internal/serverdefinition"
	"alloy/server"
	"alloy/service"
	"context"

	"github.com/zalando/go-keyring"
)

func TestDeleteRequiresApprovalAndStopsServer(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "teralith")

	var out strings.Builder
	if err := Run(t.Context(), []string{"teralith", "delete"}, nil, &out); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatal("noninteractive deletion did not require approval:", err)
	}

	if !strings.Contains(command(t, "teralith", "status"), "live") {
		t.Fatal("unapproved deletion stopped server")
	}

	var result deletion
	if err := json.Unmarshal([]byte(command(t, "teralith", "delete", "--yes", "--json")), &result); err != nil {
		t.Fatal(err)
	}

	if !result.Deleted || result.Directory != filepath.Join(root, "teralith") {
		t.Fatalf("deletion result = %+v", result)
	}

	if _, err := os.Lstat(result.Directory); !os.IsNotExist(err) {
		t.Fatal("server directory was not deleted")
	}

	if got := command(t, "list", "--json"); strings.TrimSpace(got) != "[]" {
		t.Fatal("listing recreated deleted server:", got)
	}
}

func TestDeletePreservesUnknownFilesAndOtherServers(t *testing.T) {
	root := testHome(t)
	project := filepath.Join(filepath.Dir(root), "project")
	command(t, "create", project, "--name", "here")
	command(t, "create", "--name", "other")

	dir, err := localstate.Directory(root, "here")
	if err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(dir, "user-notes.txt")
	if err := os.WriteFile(file, []byte("keep me"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := Run(t.Context(), []string{"here", "delete", "--yes"}, nil, &strings.Builder{}); err == nil {
		t.Fatal("deleted unexpected user file")
	}

	if data, err := os.ReadFile(file); err != nil || string(data) != "keep me" {
		t.Fatal("user content lost")
	}

	if !strings.Contains(command(t, "here", "status"), "live") {
		t.Fatal("refused deletion stopped server")
	}

	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}

	command(t, "here", "delete", "--yes")

	locations, err := localstate.Locations(root)
	if err != nil || locations["here"] != "" {
		t.Fatal("deleted project location retained")
	}

	if info, err := os.Stat(project); err != nil || !info.IsDir() {
		t.Fatal("deletion removed project parent")
	}

	if !strings.Contains(command(t, "other", "status"), "live") {
		t.Fatal("deletion affected another server")
	}
}

func TestDeletionRejectsSymlinksAndDirectories(t *testing.T) {
	dir := t.TempDir()

	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(outside, filepath.Join(dir, "server.log")); err != nil {
		t.Fatal(err)
	}

	if _, err := serverFiles(dir); err == nil {
		t.Fatal("accepted symlink in server state")
	}

	if err := os.Remove(filepath.Join(dir, "server.log")); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(filepath.Join(dir, "events.sqlite"), 0700); err != nil {
		t.Fatal(err)
	}

	if _, err := serverFiles(dir); err == nil {
		t.Fatal("accepted directory in place of a server file")
	}

	if data, err := os.ReadFile(outside); err != nil || string(data) != "keep" {
		t.Fatal("outside content changed")
	}
}

func TestDeletionRemovesOnlySelectedServerCredentials(t *testing.T) {
	root := testHome(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)

	servers := map[string]*server.Server{}

	for _, name := range []string{"first", "second"} {
		command(t, "create", "--clean", "--name", name)

		cfg, err := readConfig(root, name)
		if err != nil {
			t.Fatal(err)
		}

		cfg = configureTestResources(t, root, name, map[string]serverdefinition.Resource{"gemini": keyResource("google")})
		command(t, name, "stop")

		srv, err := compose(cfg)
		if err != nil {
			t.Fatal(err)
		}

		if err := srv.LoginAuth(t.Context(), service.LoginOptions{ReadSecret: func(context.Context) (string, error) { return name + "-secret", nil }}, "provider/gemini"); err != nil {
			t.Fatal(err)
		}

		servers[name] = srv
	}

	// Removing a declaration does not erase its managed record immediately,
	// but deleting the server must still clean up its historical profile IDs.
	configureTestResources(t, root, "first", map[string]serverdefinition.Resource{})

	command(t, "first", "delete", "--yes")

	if state, err := servers["first"].AuthStatus(t.Context(), "provider/gemini"); err != nil || state.State != "setup_required" {
		t.Fatal("deleted account credential retained:", state, err)
	}

	if state, err := servers["second"].AuthStatus(t.Context(), "provider/gemini"); err != nil || state.State != "ready" {
		t.Fatal("deletion affected another server's credentials:", state, err)
	}
}
