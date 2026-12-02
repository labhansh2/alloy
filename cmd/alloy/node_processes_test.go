package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"alloy/internal/localstate"
)

func TestTrackedNodeWithoutHandshake(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "teralith")

	project := filepath.Join(filepath.Dir(root), "worker")
	existingNode(t, project, "worker")

	if err := os.WriteFile(filepath.Join(project, "node.yaml"), []byte("name: worker\nrun: {command: [sleep, '30']}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	command(t, "teralith", "node", "add", project)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- Run(ctx, []string{"teralith", "node", "run", "worker"}, nil, io.Discard) }()

	finished := false

	t.Cleanup(func() {
		cancel()

		if !finished {
			select {
			case <-done:
			case <-time.After(8 * time.Second):
				t.Error("tracked node did not stop")
			}
		}
	})

	var list nodeList

	deadline := time.Now().Add(5 * time.Second)

	for {
		list = readNodeList(t, "teralith")
		if len(list.Nodes) == 1 && list.Nodes[0].Process == "running" {
			break
		}

		if time.Now().After(deadline) {
			t.Fatalf("process never observed: %+v", list)
		}

		time.Sleep(10 * time.Millisecond)
	}

	n := list.Nodes[0]
	if n.Live == nil || *n.Live || len(n.Sessions) != 0 || len(n.Processes) != 1 || n.Processes[0].PID <= 0 {
		t.Fatalf("process/session states mixed: %+v", n)
	}

	if n.Processes[0].Directory != n.Directory {
		t.Fatal("process lost project path")
	}

	text := command(t, "teralith", "node", "list")
	if !strings.Contains(text, "process running") || !strings.Contains(text, "no observed session") || strings.Contains(text, "offline") {
		t.Fatal(text)
	}

	cfg, err := readConfig(root, "teralith")
	if err != nil {
		t.Fatal(err)
	}

	cfg.Account = "replacement-server"
	if processes, err := trackedNodeProcesses(root, cfg); err != nil || len(processes) != 0 {
		t.Fatal("tracking leaked to a replacement server", err)
	}

	command(t, "teralith", "stop")

	list = readNodeList(t, "teralith")
	if list.Reachable || list.Nodes[0].Live != nil || list.Nodes[0].Process != "running" {
		t.Fatal("server reachability erased local process evidence")
	}

	command(t, "teralith", "node", "remove", "worker")

	list = readNodeList(t, "teralith")
	if len(list.Nodes) != 1 || list.Nodes[0].Registered || list.Nodes[0].Process != "running" {
		t.Fatal("unregistration hid running process")
	}

	cancel()

	select {
	case err := <-done:
		finished = true

		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("cancel did not stop process")
	}

	if got := readNodeList(t, "teralith"); len(got.Nodes) != 0 {
		t.Fatalf("process remained after exit: %+v", got)
	}
}

func TestStaleNodeProcessRecordIsNotLiveness(t *testing.T) {
	root := testHome(t)
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}

	dir, err := nodeProcessDirectory(root, true)
	if err != nil {
		t.Fatal(err)
	}

	cfg := config{Name: "teralith", Account: "account"}
	// Even a real, currently running PID is not evidence without its held lease.
	process := nodeProcess{Name: "worker", Server: cfg.Name, Account: cfg.Account, Directory: root, PID: os.Getpid(), LauncherPID: os.Getpid(), StartedAt: time.Now()}
	if err := localstate.WriteJSON(filepath.Join(dir, "run-stale.json"), process); err != nil {
		t.Fatal(err)
	}

	if got, err := trackedNodeProcesses(root, cfg); err != nil || len(got) != 0 {
		t.Fatalf("stale PID reported as running: %+v, %v", got, err)
	}
}

func TestNodeProcessDirectoryPermissions(t *testing.T) {
	root := testHome(t)
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(root, ".node-runs")
	if err := os.Symlink(t.TempDir(), dir); err != nil {
		t.Fatal(err)
	}

	if _, err := nodeProcessDirectory(root, true); err == nil {
		t.Fatal("accepted symlink tracking directory")
	}
}

func TestTrackedLaunchFailureCleansLease(t *testing.T) {
	root := testHome(t)
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}

	a := app{root: root}

	cfg := config{Name: "teralith", Account: "account"}
	if err := a.runTrackedNode(t.Context(), cfg, "worker", root, exec.Command("missing-alloy-tracking-test-executable")); err == nil {
		t.Fatal("expected launch failure")
	}

	entries, err := os.ReadDir(filepath.Join(root, ".node-runs"))
	if err != nil || len(entries) != 0 {
		t.Fatal("failed launch left tracking records", err)
	}
}

func TestMultipleTrackedLaunches(t *testing.T) {
	root := testHome(t)
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}

	a := app{root: root}
	cfg := config{Name: "teralith", Account: "account"}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 2)
	remaining := 2

	t.Cleanup(func() {
		cancel()

		for remaining > 0 {
			select {
			case <-done:
				remaining--
			case <-time.After(8 * time.Second):
				t.Error("tracked launch leaked")
				return
			}
		}
	})

	for range 2 {
		go func() { done <- a.runTrackedNode(ctx, cfg, "worker", root, exec.Command("sleep", "30")) }()
	}

	deadline := time.Now().Add(5 * time.Second)

	for {
		processes, err := trackedNodeProcesses(root, cfg)
		if err != nil {
			t.Fatal(err)
		}

		if len(processes) == 2 {
			if processes[0].PID == processes[1].PID {
				t.Fatal("launches were collapsed")
			}

			break
		}

		if time.Now().After(deadline) {
			t.Fatal("did not observe both launches")
		}

		time.Sleep(10 * time.Millisecond)
	}

	cancel()

	for remaining > 0 {
		select {
		case err := <-done:
			remaining--

			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		case <-time.After(8 * time.Second):
			t.Fatal("cancel did not stop launches")
		}
	}

	if processes, err := trackedNodeProcesses(root, cfg); err != nil || len(processes) != 0 {
		t.Fatal("tracking survived process exit", err)
	}
}
