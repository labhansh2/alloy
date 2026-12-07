package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"alloy/internal/localstate"
)

func TestSupervisorRecoveryPreservesAcceptedDefinitionAndStops(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "default")

	cfg, err := readConfig(root, "default")
	if err != nil {
		t.Fatal(err)
	}

	installed := installation{Version: 1, Server: cfg.Name, Account: cfg.Account}
	before, _ := localstate.Read(root, cfg.Name)
	// Simulate the observed effect of a crash: the daemon is gone but no
	// explicit user stop was recorded. The supervisor must recover it.
	if err := stop(t.Context(), root, cfg.Name); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(root, cfg.Name, "server.json")

	invalid := []byte(`{"schema_version":999}`)
	if err := os.WriteFile(path, invalid, 0600); err != nil {
		t.Fatal(err)
	}

	if err := superviseStep(t.Context(), root, installed); err != nil {
		t.Fatal(err)
	}

	after, err := localstate.Read(root, cfg.Name)
	if err != nil || after.Token == before.Token {
		t.Fatal("server not recovered", after, err)
	}

	data, _ := os.ReadFile(path)
	if !bytes.Equal(data, invalid) {
		t.Fatal("recovery rewrote authored config")
	}

	var status serverView
	if err := control(t.Context(), root, cfg.Name, "GET", "/status", &status); err != nil || status.AppliedRevision != definitionRevision(cfg.Definition) {
		t.Fatal("recovery did not use accepted revision", status, err)
	}
	// Stop must work even with an invalid authored definition, and be durable.
	command(t, cfg.Name, "stop")

	for range 2 {
		if err := superviseStep(t.Context(), root, installed); err != nil {
			t.Fatal(err)
		}

		if live, err := daemonRunning(t.Context(), root, cfg.Name); err != nil || live {
			t.Fatal("explicit stop was ignored", live, err)
		}
	}
	// Restore an authored candidate; explicit start resumes normal recovery.
	if err := localstate.WriteJSON(path, cfg.Definition); err != nil {
		t.Fatal(err)
	}

	command(t, cfg.Name, "start")

	stopped, err := explicitlyStopped(root, cfg.Name)
	if err != nil || stopped {
		t.Fatal("start did not clear stop intention", stopped, err)
	}

	if err := stop(t.Context(), root, cfg.Name); err != nil {
		t.Fatal(err)
	}

	if err := superviseStep(t.Context(), root, installed); err != nil {
		t.Fatal(err)
	}
}

func TestSupervisorDoesNotActivateValidPendingEdits(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--clean", "--name", "default")

	cfg, _ := readConfig(root, "default")
	installed := installation{Version: 1, Server: cfg.Name, Account: cfg.Account}

	d := newServerDefinition(cfg.Name, false)
	if err := localstate.WriteJSON(filepath.Join(root, cfg.Name, "server.json"), d); err != nil {
		t.Fatal(err)
	}

	if err := stop(t.Context(), root, cfg.Name); err != nil {
		t.Fatal(err)
	}

	if err := superviseStep(t.Context(), root, installed); err != nil {
		t.Fatal(err)
	}

	var status serverView
	if err := control(t.Context(), root, cfg.Name, "GET", "/status", &status); err != nil || status.AppliedRevision != definitionRevision(cfg.Definition) {
		t.Fatal("pending edit activated during recovery", status, err)
	}

	if err := stop(t.Context(), root, cfg.Name); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(filepath.Join(root, cfg.Name, "last-applied.json")); err != nil {
		t.Fatal(err)
	}

	if err := superviseStep(t.Context(), root, installed); err == nil {
		t.Fatal("missing accepted snapshot activated unaccepted edits")
	}

	if live, err := daemonRunning(t.Context(), root, cfg.Name); err != nil || live {
		t.Fatal("recovery failed open without accepted snapshot", live, err)
	}
}

func TestSupervisorRespectsOperationLockAndIdentity(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--clean", "--name", "default")

	cfg, _ := readConfig(root, "default")
	installed := installation{Version: 1, Server: cfg.Name, Account: "wrong-identity"}

	before, _ := localstate.Read(root, cfg.Name)
	if err := superviseStep(t.Context(), root, installed); err == nil {
		t.Fatal("accepted replacement server identity")
	}

	after, _ := localstate.Read(root, cfg.Name)
	if before.Token != after.Token {
		t.Fatal("touched replacement server")
	}

	lease, err := lock(filepath.Join(root, cfg.Name, "operation.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()

	installed.Account = cfg.Account

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	if err := superviseStep(ctx, root, installed); err == nil {
		t.Fatal("recovery raced a configuration operation")
	}
}

func TestSupervisorLoopHasJoinedShutdown(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--clean", "--name", "default")

	cfg, _ := readConfig(root, "default")
	if err := localstate.WriteJSON(filepath.Join(root, "installation.json"), installation{Version: 1, Server: cfg.Name, Account: cfg.Account, Executable: "/test/alloy", Generation: "test-generation", ServiceFile: "/test/alloy.plist", ServiceDigest: serviceDigest(nil)}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- supervise(ctx, root, cfg.Name, &bytes.Buffer{}) }()

	deadline := time.Now().Add(5 * time.Second)
	for !supervisorRunning(root, installation{Generation: "test-generation"}) {
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatal("supervisor did not become ready")
		}

		time.Sleep(10 * time.Millisecond)
	}

	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("supervisor did not join shutdown")
	}

	if live, err := daemonRunning(t.Context(), root, cfg.Name); err != nil || live {
		t.Fatal("supervisor shutdown left an unowned daemon", live, err)
	}
}
