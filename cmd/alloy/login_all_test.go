package main

import (
	"alloy/internal/serverdefinition"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

func TestLoginAllReportsPartialSuccessOnce(t *testing.T) {
	root := testHome(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	command(t, "create", "--name", "teralith")

	cfg, err := readConfig(root, "teralith")
	if err != nil {
		t.Fatal(err)
	}

	cfg = configureTestResources(t, root, "teralith", map[string]serverdefinition.Resource{"openai": {Use: "alloy.openai"}, "gemini": keyResource("google"), "anthropic": keyResource("anthropic")})
	command(t, "teralith", "stop")

	path := filepath.Join(t.TempDir(), "gemini-key")

	secret := "seeded-login-all-secret"
	if err := os.WriteFile(path, []byte(secret), 0600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ALLOY_LOGIN_TOKEN_FILE_GEMINI", path)
	t.Setenv("ALLOY_LOGIN_TOKEN_FILE_OPENAI", "")
	t.Setenv("ALLOY_LOGIN_TOKEN_FILE_ANTHROPIC", "")

	var out bytes.Buffer

	err = Run(t.Context(), []string{"teralith", "login", "all", "--json"}, nil, &out)
	if err == nil {
		t.Fatal("partial failure returned success")
	}

	if strings.Contains(out.String(), secret) {
		t.Fatal("secret leaked")
	}

	var response struct {
		Kind string      `json:"kind"`
		Data loginReport `json:"data"`
	}

	decoder := json.NewDecoder(&out)
	if err := decoder.Decode(&response); err != nil {
		t.Fatal(err)
	}

	if response.Kind != "server.login_all" || response.Data.OK || len(response.Data.Results) != 3 || response.Data.Results[1].Status != "succeeded" {
		t.Fatalf("bad report: %+v", response)
	}

	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		t.Fatal("more than one JSON response", err)
	}

	updated, err := readConfig(root, "teralith")
	if err != nil {
		t.Fatal(err)
	}

	if len(updated.Resources) != 3 || definitionRevision(updated.Definition) != definitionRevision(cfg.Definition) {
		t.Fatal("batch changed configured services or lost successful state")
	}

	if (&app{root: root}).view(t.Context(), "teralith").Live {
		t.Fatal("offline batch login started daemon")
	}
}
