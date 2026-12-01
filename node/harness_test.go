package node_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"alloy/harness"
	"alloy/mcp"
	"alloy/node"
	"alloy/provider"
	"alloy/server"
)

func TestHarnessProfileRequiresIndependentGrants(t *testing.T) {
	srv := server.New()
	auth := func(*http.Request) error { return nil }

	if err := srv.AddProvider("inference", provider.Config{BaseURL: "https://example.com/v1", Auth: auth}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddMCP("notes", mcp.Config{URL: "https://example.com/mcp", Auth: auth}); err != nil {
		t.Fatal(err)
	}

	codex := harness.Profile{
		Provider: "inference", MCP: []string{"notes"},
		Codex: &harness.CodexOptions{Model: "server-default", DisableShell: true},
	}
	if err := srv.AddHarnessProfile("codex", codex); err != nil {
		t.Fatal(err)
	}

	opencode := harness.Profile{
		Provider: "inference", MCP: []string{"notes"},
		OpenCode: &harness.OpenCodeOptions{Model: "server-default", API: harness.OpenAIResponses},
	}
	if err := srv.AddHarnessProfile("opencode", opencode); err != nil {
		t.Fatal(err)
	}

	// Profiles are snapshots of the operator's configuration.
	codex.Codex.Model = "changed"
	codex.MCP[0] = "changed"

	cases := []struct {
		name    string
		token   string
		allowed bool
		grants  server.Client
	}{
		{"all", strings.Repeat("a", 32), true, server.Client{
			Providers: []string{"inference"}, MCP: []string{"notes"}, HarnessProfiles: []string{"codex", "opencode"},
		}},
		{"no-profile", strings.Repeat("b", 32), false, server.Client{
			Providers: []string{"inference"}, MCP: []string{"notes"},
		}},
		{"no-provider", strings.Repeat("c", 32), false, server.Client{
			MCP: []string{"notes"}, HarnessProfiles: []string{"codex"},
		}},
		{"no-mcp", strings.Repeat("d", 32), false, server.Client{
			Providers: []string{"inference"}, HarnessProfiles: []string{"codex"},
		}},
	}

	for _, tc := range cases {
		tc.grants.Token = tc.token
		if err := srv.AddClient(tc.name, tc.grants); err != nil {
			t.Fatal(err)
		}
	}

	start(t, srv.Run, srv.Ready())
	baseURL := "http://" + srv.Addr()

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n, err := node.New(node.Config{Name: "app", ServerURL: baseURL, ClientToken: tc.token})
			if err != nil {
				t.Fatal(err)
			}

			conn, err := n.HarnessProfile(t.Context(), "codex")
			if !tc.allowed {
				if err == nil || !strings.Contains(err.Error(), "403") {
					t.Fatalf("expected denied profile resolution, got %v", err)
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if conn.Profile.Codex == nil || conn.Profile.Codex.Model != "server-default" || !conn.Profile.Codex.DisableShell {
				t.Fatalf("unexpected Codex options: %+v", conn.Profile.Codex)
			}

			if conn.Provider.BaseURL() != baseURL+"/alloy/providers/inference/http/" || conn.Provider.Token() != tc.token ||
				conn.MCP["notes"].URL() != baseURL+"/v1/mcp/notes/http" || conn.MCP["notes"].Token() != tc.token {
				t.Fatal("incorrect local connection settings")
			}

			body, err := json.Marshal(conn)
			if err != nil {
				t.Fatal(err)
			}

			if strings.Contains(string(body), tc.token) {
				t.Fatal("connection JSON exposed the client token")
			}

			other, err := n.HarnessProfile(t.Context(), "opencode")
			if err != nil || other.Profile.OpenCode == nil || other.Profile.OpenCode.API != harness.OpenAIResponses {
				t.Fatalf("incorrect OpenCode profile: %v", err)
			}

			srv.RevokeClient(tc.name)

			if _, err := n.HarnessProfile(t.Context(), "codex"); err == nil || !strings.Contains(err.Error(), "401") {
				t.Fatalf("revoked client could resolve profile: %v", err)
			}
		})
	}
}

func TestHarnessProfileRejectsInvalidRegistration(t *testing.T) {
	srv := server.New()

	profile := harness.Profile{Provider: "missing", Codex: &harness.CodexOptions{}}
	if err := srv.AddHarnessProfile("notes", profile); err == nil {
		t.Fatal("accepted a profile referencing an unregistered provider")
	}

	if err := srv.AddProvider("inference", provider.Config{
		BaseURL: "https://example.com", Auth: func(*http.Request) error { return nil },
	}); err != nil {
		t.Fatal(err)
	}

	profile.Provider = "inference"

	profile.MCP = []string{"missing"}
	if err := srv.AddHarnessProfile("notes", profile); err == nil {
		t.Fatal("accepted a profile referencing an unregistered MCP server")
	}

	profile.MCP = nil

	profile.OpenCode = &harness.OpenCodeOptions{Model: "model", API: harness.OpenAIResponses}
	if err := srv.AddHarnessProfile("notes", profile); err == nil {
		t.Fatal("accepted a profile with two native option sets")
	}

	profile.OpenCode = nil
	if err := srv.AddHarnessProfile("notes", profile); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddHarnessProfile("notes", profile); err == nil {
		t.Fatal("replaced a registered profile")
	}

	start(t, srv.Run, srv.Ready())

	if err := srv.AddHarnessProfile("late", profile); err == nil {
		t.Fatal("accepted a profile after startup")
	}
}
