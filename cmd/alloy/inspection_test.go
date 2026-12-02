package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"alloy/harness"
)

func TestResourceInspectionIsGroupedAndSafe(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "teralith")

	cfg, err := readConfig(root, "teralith")
	if err != nil {
		t.Fatal(err)
	}

	cfg.Resources = []string{"openai", "notion"}

	cfg.HarnessProfiles = map[string]harness.Profile{"notes": {Provider: "openai", MCP: []string{"notion"}, Codex: &harness.CodexOptions{Model: "sk-seeded-secret"}}}
	if err := localstateWriteConfig(root, cfg); err != nil {
		t.Fatal(err)
	}
	// No upstream credentials are configured. Inspection must still work.
	var groups resourceGroups
	if err := json.Unmarshal([]byte(command(t, "teralith", "resources", "--json")), &groups); err != nil {
		t.Fatal(err)
	}

	if len(groups.Providers) != 1 || len(groups.MCPs) != 1 || len(groups.HarnessProfiles) != 1 {
		t.Fatal(groups)
	}

	if groups.HarnessProfiles[0].Details != nil {
		t.Fatal("profile options leaked into summary")
	}

	text := command(t, "teralith", "--details")
	if !strings.Contains(text, "Harness profiles") || !strings.Contains(text, "State directory") || strings.Contains(text, "sk-seeded-secret") {
		t.Fatal(text)
	}

	for _, category := range []string{"providers", "mcps", "harness-profiles"} {
		name := map[string]string{"providers": "openai", "mcps": "notion", "harness-profiles": "notes"}[category]

		output := command(t, "teralith", category, "inspect", name, "--json")
		if strings.Contains(output, "sk-seeded-secret") {
			t.Fatal("inspection leaked seeded secret")
		}

		var resource resourceView
		if err := json.Unmarshal([]byte(output), &resource); err != nil || resource.Details == nil {
			t.Fatal(err, output)
		}
	}

	if err := Run(t.Context(), []string{"teralith", "providers", "inspect", "missing"}, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("unknown resource succeeded")
	}

	invalid := resourceCatalog(config{HarnessProfiles: map[string]harness.Profile{"broken": {Provider: "missing", Codex: &harness.CodexOptions{}}}}, true)
	if len(invalid.HarnessProfiles[0].Details["problems"].([]string)) == 0 {
		t.Fatal("missing dependencies not reported")
	}
}

func TestInspectionRedactsKnownSecretLocations(t *testing.T) {
	value := map[string]any{"command": []string{"tool", "--token", "seeded-secret", "--api-key=another-secret", "https://user:password@example.test/a?key=query-secret"}, "token": "raw-secret", "text": "Bearer header-secret sk-key-secret\x1b[31m"}

	data, _ := json.Marshal(safeOutput(value))
	for _, secret := range []string{"seeded-secret", "another-secret", "password", "query-secret", "raw-secret", "header-secret", "sk-key-secret", "\\u001b"} {
		if strings.Contains(string(data), secret) {
			t.Fatal("secret/control escaped redaction", string(data))
		}
	}
}
