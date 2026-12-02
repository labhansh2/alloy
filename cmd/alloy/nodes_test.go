package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"alloy/internal/localstate"
	"alloy/node"

	"golang.org/x/mod/modfile"
)

func readNodeList(t *testing.T, server string) nodeList {
	t.Helper()

	var result nodeList
	if err := json.Unmarshal([]byte(command(t, server, "node", "list", "--json")), &result); err != nil {
		t.Fatal(err)
	}

	return result
}

func existingNode(t *testing.T, path, name string) {
	t.Helper()

	if err := os.MkdirAll(path, 0755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(path, "node.yaml"), []byte("name: "+name+"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(path, "user-code.txt"), []byte("untouched"), 0644); err != nil {
		t.Fatal(err)
	}
}

func startTestNode(t *testing.T, server, name string) {
	t.Helper()

	n, err := node.New(node.Config{Name: name, ServerName: server})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- n.Run(ctx) }()

	finished := false

	t.Cleanup(func() {
		cancel()

		if finished {
			return
		}

		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("node did not stop")
		}
	})

	select {
	case <-n.Ready():
	case err := <-done:
		finished = true

		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("node did not connect")
	}
}

func TestNodeScaffoldAndRegistration(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "teralith")

	before, err := localstate.Read(root, "teralith")
	if err != nil {
		t.Fatal(err)
	}

	project := filepath.Join(filepath.Dir(root), "notes-worker")

	var result nodeChange
	if err := json.Unmarshal([]byte(command(t, "teralith", "node", "create", project, "--json")), &result); err != nil {
		t.Fatal(err)
	}

	canonical, err := filepath.EvalSymlinks(project)
	if err != nil {
		t.Fatal(err)
	}

	if !result.Created || !result.Registered || result.Name != "notes-worker" || result.Directory != canonical {
		t.Fatalf("result = %+v", result)
	}

	definition, err := node.LoadDefinition(filepath.Join(project, "node.yaml"))
	if err != nil || definition.Name != "notes-worker" {
		t.Fatalf("definition = %+v, %v", definition, err)
	}

	data, err := os.ReadFile(filepath.Join(project, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}

	module, err := modfile.Parse("go.mod", data, nil)
	if err != nil || len(module.Replace) != 1 || module.Replace[0].Old.Path != "alloy" {
		t.Fatalf("invalid scaffold module: %v", err)
	}

	main, err := os.ReadFile(filepath.Join(project, "main.go"))
	if err != nil || !strings.Contains(string(main), "node.LoadDefinition") || !strings.Contains(string(main), "ALLOY_SERVER_NAME") || strings.Contains(string(main), `"teralith"`) {
		t.Fatal("generated main must read its YAML and accept a runtime server binding")
	}

	if _, err := os.Stat(filepath.Join(project, "go.sum")); !os.IsNotExist(err) {
		t.Fatal("creation unexpectedly installed dependencies")
	}

	list := readNodeList(t, "teralith")
	if !list.Reachable || len(list.Nodes) != 1 || !list.Nodes[0].Registered || list.Nodes[0].Definition != "valid" || list.Nodes[0].Live == nil || *list.Nodes[0].Live {
		t.Fatalf("list = %+v", list)
	}

	after, err := localstate.Read(root, "teralith")
	if err != nil || before.Token != after.Token {
		t.Fatal("registration restarted server")
	}

	command(t, "teralith", "node", "remove", "notes-worker")

	if _, err := os.Stat(filepath.Join(project, "main.go")); err != nil {
		t.Fatal("remove deleted source")
	}

	command(t, "teralith", "node", "add", project)
	command(t, "teralith", "delete", "--yes")

	if _, err := os.Stat(filepath.Join(project, "node.yaml")); err != nil {
		t.Fatal("server deletion traversed node source")
	}
}

func TestNodeCreateUsesExistingParentWithExplicitName(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "teralith")

	parent := filepath.Join(filepath.Dir(root), "examples")
	if err := os.Mkdir(parent, 0755); err != nil {
		t.Fatal(err)
	}

	t.Chdir(filepath.Dir(root))

	if err := os.WriteFile(filepath.Join(parent, "existing.txt"), []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}

	result := command(t, "teralith", "node", "create", "examples/", "--name", "test", "--json")

	var registered nodeChange
	if err := json.Unmarshal([]byte(result), &registered); err != nil {
		t.Fatal(err)
	}

	canonicalParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		t.Fatal(err)
	}

	expected := filepath.Join(canonicalParent, "test")
	if !registered.Created || registered.Name != "test" || registered.Directory != expected {
		t.Fatalf("registration = %+v", registered)
	}

	if _, err := node.LoadDefinition(filepath.Join(expected, "node.yaml")); err != nil {
		t.Fatal(err)
	}

	if data, err := os.ReadFile(filepath.Join(parent, "existing.txt")); err != nil || string(data) != "keep" {
		t.Fatal("parent content changed")
	}

	if err := Run(t.Context(), []string{"teralith", "node", "create", "examples/"}, nil, &strings.Builder{}); err == nil {
		t.Fatal("existing directory without explicit name should be rejected")
	}

	if err := Run(t.Context(), []string{"teralith", "node", "create", "examples/test", "--name", "other"}, nil, &strings.Builder{}); err == nil {
		t.Fatal("existing node project should direct to add")
	}
}

func TestAddOfflineNodeAndDefinitionChanges(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "teralith")
	command(t, "teralith", "stop")

	project := filepath.Join(filepath.Dir(root), "existing")
	existingNode(t, project, "watcher")
	command(t, "teralith", "node", "add", project)
	command(t, "teralith", "node", "add", project) // Idempotent.

	list := readNodeList(t, "teralith")
	if list.Reachable || len(list.Nodes) != 1 || list.Nodes[0].Live != nil || list.Nodes[0].Definition != "valid" {
		t.Fatalf("list = %+v", list)
	}

	if err := os.WriteFile(filepath.Join(project, "node.yaml"), []byte("name: renamed\n"), 0644); err != nil {
		t.Fatal(err)
	}

	if got := readNodeList(t, "teralith").Nodes[0].Definition; got != "name changed" {
		t.Fatal(got)
	}

	if err := Run(t.Context(), []string{"teralith", "node", "add", project}, nil, &strings.Builder{}); err == nil {
		t.Fatal("renamed project silently changed registration")
	}

	if err := os.Remove(filepath.Join(project, "node.yaml")); err != nil {
		t.Fatal(err)
	}

	if got := readNodeList(t, "teralith").Nodes[0].Definition; got != "missing" {
		t.Fatal(got)
	}

	command(t, "teralith", "node", "remove", "watcher")

	if data, err := os.ReadFile(filepath.Join(project, "user-code.txt")); err != nil || string(data) != "untouched" {
		t.Fatal("existing code changed")
	}
}

func TestRegisteredAndUnregisteredLiveSessions(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "teralith")

	project := filepath.Join(filepath.Dir(root), "existing")
	existingNode(t, project, "watcher")
	command(t, "teralith", "node", "add", project)
	startTestNode(t, "teralith", "watcher")
	startTestNode(t, "teralith", "watcher")
	startTestNode(t, "teralith", "anonymous-project")

	var list nodeList
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		list = readNodeList(t, "teralith")
		if len(list.Nodes) == 2 && len(list.Nodes[1].Sessions) == 2 {
			break
		}

		time.Sleep(time.Millisecond)
	}

	if len(list.Nodes) != 2 || list.Nodes[0].Registered || !list.Nodes[1].Registered || len(list.Nodes[1].Sessions) != 2 {
		t.Fatalf("list = %+v", list)
	}

	command(t, "teralith", "node", "remove", "watcher")

	list = readNodeList(t, "teralith")
	if len(list.Nodes) != 2 || list.Nodes[1].Registered || list.Nodes[1].Live == nil || !*list.Nodes[1].Live {
		t.Fatal("unregistering stopped the node or hid live sessions")
	}
}

func TestNodeGuardrails(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "teralith")

	project := filepath.Join(filepath.Dir(root), "existing")
	existingNode(t, project, "watcher")

	for _, args := range [][]string{
		{"create", project},
		{"create", filepath.Join(filepath.Dir(root), "invalid-sdk"), "--sdk", project},
		{"create", filepath.Join(filepath.Dir(root), "invalid-name"), "--name", "bad name"},
		{"create", "--sdk", filepath.Join(filepath.Dir(root), "missing")}, {"add", filepath.Join(filepath.Dir(root), "missing")}, {"remove", "missing"}, {"run", "watcher"},
	} {
		full := append([]string{"teralith", "node"}, args...)
		if err := Run(t.Context(), full, nil, &strings.Builder{}); err == nil {
			t.Fatalf("accepted invalid node action: %v", args)
		}
	}

	command(t, "teralith", "node", "add", project)

	other := filepath.Join(filepath.Dir(root), "duplicate")
	existingNode(t, other, "watcher")

	if err := Run(t.Context(), []string{"teralith", "node", "add", other}, nil, &strings.Builder{}); err == nil {
		t.Fatal("duplicate node name accepted")
	}

	if data, err := os.ReadFile(filepath.Join(project, "user-code.txt")); err != nil || string(data) != "untouched" {
		t.Fatal("guardrails overwrote existing source")
	}
}
