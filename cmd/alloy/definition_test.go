package main

import (
	"alloy/internal/serverdefinition"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefinitionValidationDoesNotInitializeServerState(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	t.Setenv("ALLOY_HOME", root)

	fixture := filepath.Join("..", "..", "internal", "serverdefinition", "testdata", "starter.json")
	output := command(t, "definition", "validate", fixture, "--json")

	var result struct {
		Valid bool   `json:"valid"`
		Name  string `json:"name"`
	}
	if err := json.Unmarshal([]byte(output), &result); err != nil || !result.Valid || result.Name != "teralith" {
		t.Fatalf("unexpected validation: %s (%v)", output, err)
	}

	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("validation initialized private state: %v", err)
	}

	// The schema command is also independent of server discovery/private state.
	var schema map[string]any
	if err := json.Unmarshal([]byte(command(t, "definition", "schema")), &schema); err != nil || schema["$schema"] == nil {
		t.Fatalf("invalid editor schema: %v", err)
	}

	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("schema initialized private state: %v", err)
	}

	var expected, actual bytes.Buffer
	if err := json.Compact(&expected, serverdefinition.Schema()); err != nil {
		t.Fatal(err)
	}

	if err := json.Compact(&actual, []byte(command(t, "definition", "schema", "--json"))); err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(expected.Bytes(), actual.Bytes()) {
		t.Fatal("schema JSON envelope changed schema values or integer bounds")
	}
}

func TestDefinitionValidationErrorsAreStructuredAndSafe(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	t.Setenv("ALLOY_HOME", root)
	path := filepath.Join(t.TempDir(), "server.json")

	input := `{"schema_version":1,"name":"test","access":{"mode":"same_user"},"resources":{"a":{"kind":"mcp","endpoint":"https://user:secret@example.com"}}}`
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer

	err := Run(context.Background(), []string{"definition", "validate", path, "--json"}, nil, &out)
	if err == nil || strings.Contains(out.String(), "secret") {
		t.Fatalf("missing or unsafe failure: %v; %s", err, out.String())
	}

	var result struct {
		Kind  string       `json:"kind"`
		Error commandError `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Kind != "error" || result.Error.Code != "definition_invalid" {
		t.Fatalf("invalid structured failure: %v; %s", err, out.String())
	}

	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("failed validation initialized private state: %v", err)
	}
}

func TestDefinitionCommandHelpAndArguments(t *testing.T) {
	t.Setenv("ALLOY_HOME", filepath.Join(t.TempDir(), "absent"))

	if output := command(t, "definition", "--help"); !strings.Contains(output, "does not apply") {
		t.Fatalf("missing validation boundary: %s", output)
	}

	for _, args := range [][]string{
		{"definition"}, {"definition", "validate"}, {"definition", "schema", "extra"},
		{"definition", "apply", "server.json"}, {"definition", "validate", "does-not-exist.json"},
	} {
		var out bytes.Buffer
		if err := Run(context.Background(), args, nil, &out); err == nil {
			t.Fatalf("invalid command accepted: %v", args)
		}
	}
}
