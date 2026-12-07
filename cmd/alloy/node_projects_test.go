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
	"time"

	"alloy/internal/localstate"
	"alloy/internal/serverdefinition"
	"alloy/node"
)

func TestServerlessNodeCreationAndIndex(t *testing.T) {
	root := testHome(t)

	var result nodeChange
	if err := json.Unmarshal([]byte(command(t, "node", "create", "--name", "watch-deployment", "--json")), &result); err != nil {
		t.Fatal(err)
	}

	want := filepath.Join(root, "nodes", "watch-deployment")

	want, err := filepath.EvalSymlinks(want)
	if err != nil {
		t.Fatal(err)
	}

	if result.Directory != want || result.Registered || result.Server != "" {
		t.Fatalf("creation attached a server: %+v", result)
	}

	if all, err := configs(root); err != nil || len(all) != 0 {
		t.Fatal("node create bootstrapped a server", err)
	}

	d, err := node.LoadDefinition(filepath.Join(want, "node.yaml"))
	if err != nil || d.Name != "watch-deployment" || d.Run == nil {
		t.Fatal(d, err)
	}

	var projects []nodeProjectView
	if err := json.Unmarshal([]byte(command(t, "node", "list", "--json")), &projects); err != nil {
		t.Fatal(err)
	}

	if len(projects) != 1 || len(projects[0].Servers) != 0 || len(projects[0].Instances) != 0 {
		t.Fatalf("unattached node missing: %+v", projects)
	}

	if err := Run(t.Context(), []string{"node", "create", "--name", "watch-deployment"}, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("overwrote existing project")
	}

	command(t, "node", "create")

	if _, err := os.Stat(filepath.Join(root, "nodes", "iron", "node.yaml")); err != nil {
		t.Fatal("default suggestion is not a metal", err)
	}

	for _, bad := range []string{".", ".."} {
		if err := Run(t.Context(), []string{"node", "create", "--name", bad}, nil, &bytes.Buffer{}); err == nil {
			t.Fatal("accepted traversal default destination")
		}
	}
}

func TestServerlessRunDoesNotRegister(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "electrum")

	project := filepath.Join(filepath.Dir(root), "unattached")
	existingNode(t, project, "watcher")

	if err := os.WriteFile(filepath.Join(project, "node.yaml"), []byte("name: watcher\nrun: {command: [sh, -c, 'printf %s \"$ALLOY_SERVER_NAME\"']}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	if got := command(t, "node", "run", project); got != "electrum" {
		t.Fatal(got)
	}

	if got := command(t, "node", "run", "watcher"); got != "electrum" {
		t.Fatal(got)
	}

	cfg, err := readConfig(root, "electrum")
	if err != nil || len(cfg.Nodes) != 0 {
		t.Fatal("run implicitly registered a node", err)
	}

	command(t, "create", "--name", "teralith")

	var out bytes.Buffer

	err = Run(t.Context(), []string{"node", "run", "watcher", "--json"}, nil, &out)
	if err == nil {
		t.Fatal("streaming run accepted JSON")
	}

	err = Run(t.Context(), []string{"node", "run", "watcher"}, nil, &bytes.Buffer{})

	var failure *commandError
	if !errors.As(err, &failure) || failure.Code != "server_selection_required" {
		t.Fatal(err)
	}

	if got := command(t, "node", "run", "watcher", "--server", "teralith"); got != "teralith" {
		t.Fatal(got)
	}

	command(t, "electrum", "node", "add", project)

	if got := command(t, "node", "run", "watcher"); got != "electrum" {
		t.Fatal(got)
	}

	if got := command(t, "node", "run", "watcher", "--server", "teralith"); got != "teralith" {
		t.Fatal("explicit unregistered target failed", got)
	}

	unregistered, err := readConfig(root, "teralith")
	if err != nil || len(unregistered.Nodes) != 0 {
		t.Fatal("explicit override registered the node", err)
	}

	command(t, "teralith", "node", "add", project)

	if err := Run(t.Context(), []string{"node", "run", "watcher"}, nil, &bytes.Buffer{}); !errors.As(err, &failure) || failure.Code != "server_selection_required" {
		t.Fatal(err)
	}

	var projects []nodeProjectView
	if err := json.Unmarshal([]byte(command(t, "node", "list", "--json")), &projects); err != nil {
		t.Fatal(err)
	}

	if len(projects) != 1 || len(projects[0].Servers) != 2 {
		t.Fatalf("bindings not merged: %+v", projects)
	}

	command(t, "teralith", "stop")

	err = Run(t.Context(), []string{"node", "run", "watcher", "--server", "teralith"}, nil, &bytes.Buffer{})
	if !errors.As(err, &failure) || failure.Code != "server_unreachable" {
		t.Fatal(err)
	}
}

func TestDuplicateNamesRequireProjectSelection(t *testing.T) {
	root := testHome(t)
	for _, sub := range []string{"a", "b"} {
		command(t, "node", "create", filepath.Join(filepath.Dir(root), sub), "--name", "worker")
	}

	err := Run(t.Context(), []string{"node", "inspect", "worker"}, nil, &bytes.Buffer{})

	var failure *commandError
	if !errors.As(err, &failure) || failure.Code != "node_reference_ambiguous" {
		t.Fatal(err)
	}

	command(t, "node", "inspect", filepath.Join(filepath.Dir(root), "a"), "--details")
}

func TestJSONEnvelopeErrorsAndHelp(t *testing.T) {
	testHome(t)

	var out bytes.Buffer

	err := Run(t.Context(), []string{"node", "inspect", "missing", "--json"}, nil, &out)
	if err == nil {
		t.Fatal("missing node succeeded")
	}

	var response struct {
		SchemaVersion int          `json:"schema_version"`
		Kind          string       `json:"kind"`
		Error         commandError `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &response); err != nil {
		t.Fatal(err)
	}

	if response.SchemaVersion != 1 || response.Kind != "error" || response.Error.Code != "node_not_found" {
		t.Fatalf("bad error: %s", out.String())
	}

	if got := command(t, "node", "--help"); !strings.Contains(got, "Alloy nodes") || strings.Contains(got, "logout <resource>") {
		t.Fatal(got)
	}

	var value map[string]string
	if err := json.Unmarshal([]byte(command(t, "node", "--help", "--json")), &value); err != nil || value["usage"] == "" {
		t.Fatal(err)
	}
}

func TestReservedServerEscape(t *testing.T) {
	root := testHome(t)
	if err := privateDirectory(filepath.Join(root, "node")); err != nil {
		t.Fatal(err)
	}

	definition := serverdefinition.Definition{SchemaVersion: 1, Name: "node", Access: serverdefinition.Access{Mode: "same_user"}, Resources: map[string]serverdefinition.Resource{}}
	if err := localstate.WriteJSON(filepath.Join(root, "node", "server.json"), definition); err != nil {
		t.Fatal(err)
	}

	if err := localstate.WriteJSON(filepath.Join(root, "node", "state.json"), privateConfig{Version: 1, Name: "node", Account: "test"}); err != nil {
		t.Fatal(err)
	}

	command(t, "server", "node", "--details")

	if err := Run(context.Background(), []string{"create", "--name", "server"}, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("reserved a conflicting server name")
	}
}

func TestDefaultNodeDirectoryRejectsSymlinks(t *testing.T) {
	root := testHome(t)
	if err := privateDirectory(root); err != nil {
		t.Fatal(err)
	}

	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "nodes")); err != nil {
		t.Fatal(err)
	}

	if err := Run(t.Context(), []string{"node", "create", "--name", "copper"}, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("default location followed a symlink")
	}

	if _, err := os.Stat(filepath.Join(outside, "copper")); !os.IsNotExist(err) {
		t.Fatal("created project outside default location")
	}
}

func TestNodeInspectionSeparatesObservedSessions(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "electrum")

	project := filepath.Join(filepath.Dir(root), "worker")
	existingNode(t, project, "worker")
	command(t, "electrum", "node", "add", project)
	startTestNode(t, "electrum", "worker")

	var view nodeProjectView

	deadline := time.Now().Add(3 * time.Second)

	for {
		if err := json.Unmarshal([]byte(command(t, "node", "inspect", "worker", "--json")), &view); err != nil {
			t.Fatal(err)
		}

		if len(view.SessionObservations) == 1 && len(view.SessionObservations[0].Sessions) == 1 {
			break
		}

		if time.Now().After(deadline) {
			t.Fatal("session missing from node inspection")
		}

		time.Sleep(10 * time.Millisecond)
	}

	if len(view.Instances) != 0 || view.SessionObservations[0].MatchedBy != "declared_name_not_verified_project_identity" {
		t.Fatal("session implied process identity", view)
	}

	unreachable := []nodeProjectView{{Name: "worker"}}
	(&app{root: root}).observeProjectSessions(t.Context(), unreachable, []config{{Name: "absent"}}, "")

	if len(unreachable[0].SessionObservations) != 1 || unreachable[0].SessionObservations[0].Reachable {
		t.Fatal("unreachable server reported as observed")
	}
}
