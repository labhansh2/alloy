package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"alloy/internal/serverdefinition"
	"alloy/node"
	native "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/zalando/go-keyring"
)

func TestJSONExampleThroughPublicSDKNodes(t *testing.T) {
	root := testHome(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	t.Setenv("EXAMPLE_JSON_UPSTREAM_KEY", "json-upstream-key")

	file, err := os.Open("../../examples/native-connections/server.json")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	d, err := serverdefinition.Decode(file)
	if err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/github/user", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer json-upstream-key" {
			t.Error("HTTP authority missing")
		}

		io.WriteString(w, `{"login":"json-test-user"}`)
	})

	for _, fixture := range []struct{ name, tool, text string }{
		{"agentmail", "list_inboxes", `{"inboxes":[{"inboxId":"json-test@example.com"}]}`},
		{"notion", "notion-get-self", `{"workspace":{"name":"JSON Test"}}`},
	} {
		srv := native.NewServer(&native.Implementation{Name: fixture.name, Version: "1"}, nil)
		native.AddTool(srv, &native.Tool{Name: fixture.tool}, func(context.Context, *native.CallToolRequest, struct {
			Limit int `json:"limit,omitempty"`
		}) (*native.CallToolResult, any, error) {
			return &native.CallToolResult{Content: []native.Content{&native.TextContent{Text: fixture.text}}}, nil, nil
		})

		handler := native.NewStreamableHTTPHandler(func(*http.Request) *native.Server { return srv }, &native.StreamableHTTPOptions{JSONResponse: true})

		mux.Handle("/"+fixture.name, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if fixture.name == "agentmail" && r.Header.Get("X-API-Key") != "json-upstream-key" {
				t.Error("MCP key application missing")
			}

			if r.Header.Get("Authorization") != "" {
				t.Error("Alloy authority leaked to native/public MCP")
			}

			handler.ServeHTTP(w, r)
		}))
	}

	remote := httptest.NewServer(mux)
	defer remote.Close()

	for _, name := range []string{"github", "agentmail"} {
		r := d.Resources[name]
		r.Endpoint = remote.URL + "/" + name
		r.Auth.Source = &serverdefinition.Source{Type: "environment", Env: "EXAMPLE_JSON_UPSTREAM_KEY"}
		d.Resources[name] = r
	}

	notion := d.Resources["notion"]
	notion.Endpoint = remote.URL + "/notion"
	d.Resources["notion"] = notion
	inProcessDaemon(t, root, d)

	n, err := node.New(node.Config{Name: "profile-check", ServerName: d.Name})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := n.Provider(t.Context(), "openai"); err != nil {
		t.Fatal("native provider resolution failed", err)
	}

	profile, err := n.HarnessProfile(t.Context(), "research")
	if err != nil || profile.Profile.Codex == nil || profile.Profile.Provider != "openai" {
		t.Fatal("native harness composition failed", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	for _, test := range []struct {
		name, want string
		success    bool
	}{
		{"daily-brief", "json-test-user", true},
		{"inbox-review", "JSON Test", true},
		{"openai-smoke-test", "OpenAI request failed", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			binary := filepath.Join(t.TempDir(), "node")

			build := exec.CommandContext(ctx, "go", "build", "-o", binary, "../../examples/native-connections/nodes/"+test.name)
			if output, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build: %v %s", err, output)
			}

			cmd := exec.CommandContext(ctx, binary)
			cmd.Dir = t.TempDir()

			cmd.Env = append(os.Environ(), "ALLOY_HOME="+root, "ALLOY_SERVER_NAME="+d.Name, "ALLOY_SERVER_URL=http://must-not-use.invalid", "OPENAI_MODEL=test-model")

			output, err := cmd.CombinedOutput()
			if (err == nil) != test.success || !strings.Contains(string(output), test.want) {
				t.Fatalf("node result: %v %s", err, output)
			}

			if strings.Contains(string(output), "json-upstream-key") {
				t.Fatal("upstream secret leaked")
			}
		})
	}
	// The OpenAI node deliberately fails before forwarding: this test does not
	// substitute API-key auth or claim successful live ChatGPT inference.
	states, err := authStates(t.Context(), root, configFromDefinition(d, "unused"))
	if err != nil || states["openai"].State != "setup_required" || states["notion"].State != "not_required" {
		data, _ := json.Marshal(states)
		t.Fatalf("unexpected availability: %s %v", data, err)
	}
}
