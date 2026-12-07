package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"alloy/mcp"
	"alloy/node"
	"alloy/provider/google"
	"alloy/provider/openai"
	"alloy/server"
	"alloy/service"

	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOverlappingNodes(t *testing.T) {
	// Only tests host fixtures. The runnable programs use real service declarations.
	t.Setenv("ALLOY_OPENAI_TOKEN", strings.Repeat("o", 32))
	t.Setenv("ALLOY_INBOX_TOKEN", strings.Repeat("i", 32))
	t.Setenv("ALLOY_BRIEF_TOKEN", strings.Repeat("b", 32))
	t.Setenv("EXAMPLE_UPSTREAM_KEY", "test-upstream-key")
	t.Setenv("OPENAI_MODEL", "test-model")
	t.Setenv("GEMINI_MODEL", "test-model")

	counts := map[string]*atomic.Int32{}
	for _, name := range []string{"github", "agentmail", "notion", "local", "openai", "google"} {
		counts[name] = new(atomic.Int32)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/github/user", func(w http.ResponseWriter, r *http.Request) {
		counts["github"].Add(1)

		if r.Header.Get("Authorization") != "Bearer test-upstream-key" {
			t.Error("GitHub upstream auth missing")
		}

		_, _ = io.WriteString(w, `{"login":"test-user"}`)
	})
	mux.HandleFunc("/openai/responses", func(w http.ResponseWriter, r *http.Request) {
		counts["openai"].Add(1)

		if r.Header.Get("Authorization") != "Bearer test-upstream-key" {
			t.Error("OpenAI upstream auth missing")
		}

		body, err := io.ReadAll(r.Body)
		if err != nil || !strings.Contains(string(body), `"stream":true`) || !strings.Contains(string(body), `"store":false`) {
			t.Error("OpenAI smoke test did not use the OAuth Responses contract")
		}

		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"smoke summary\"}\n\n")
		_, _ = io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_test\",\"status\":\"completed\"}}\n\n")
	})
	mux.HandleFunc("/google/v1beta/models/test-model:generateContent", func(w http.ResponseWriter, r *http.Request) {
		counts["google"].Add(1)

		if r.Header.Get("X-Goog-Api-Key") != "test-upstream-key" || r.Header.Get("Authorization") != "" {
			t.Error("Gemini upstream auth missing")
		}

		body, err := io.ReadAll(r.Body)
		if err != nil || !strings.Contains(string(body), "Suggest a short inbox-triage checklist") {
			t.Error("Gemini received unexpected request body")
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"inbox summary"}]},"finishReason":"STOP"}]}`)
	})

	for _, fixture := range []struct{ name, tool, text string }{
		{"agentmail", "list_inboxes", `{"inboxes":[{"inboxId":"test@agentmail.to"}]}`},
		{"notion", "notion-get-self", `{"workspace":{"name":"Test"},"user":{"name":"Reader"}}`},
		{"local", "workspace_files", "README.md\nmain.go"},
	} {
		upstream := native.NewServer(&native.Implementation{Name: fixture.name, Version: "1"}, nil)
		native.AddTool(upstream, &native.Tool{Name: fixture.tool}, func(_ context.Context, _ *native.CallToolRequest, input struct {
			Limit int `json:"limit,omitempty"`
		}) (*native.CallToolResult, any, error) {
			counts[fixture.name].Add(1)

			if fixture.name == "agentmail" && input.Limit != 5 {
				t.Error("AgentMail native tool arguments changed")
			}

			return &native.CallToolResult{Content: []native.Content{&native.TextContent{Text: fixture.text}}}, nil, nil
		})

		handler := native.NewStreamableHTTPHandler(func(*http.Request) *native.Server { return upstream }, &native.StreamableHTTPOptions{JSONResponse: true})

		mux.Handle("/"+fixture.name, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch fixture.name {
			case "agentmail":
				if r.Header.Get("X-Api-Key") != "test-upstream-key" || r.Header.Get("Authorization") != "" {
					t.Error("AgentMail MCP requires x-api-key, not REST bearer auth")
				}
			case "notion":
				if r.Header.Get("Authorization") != "Bearer test-upstream-key" {
					t.Error("Notion upstream auth missing")
				}
			case "local":
				if r.Header.Get("Authorization") != "" {
					t.Error("Alloy credential leaked to local MCP")
				}
			}

			handler.ServeHTTP(w, r)
		}))
	}

	upstream := httptest.NewServer(mux)
	defer upstream.Close()

	srv := server.New()

	key := service.APIKey{Header: "Authorization", Source: service.Environment("EXAMPLE_UPSTREAM_KEY")}
	if err := srv.AddHTTP("github", service.HTTP{BaseURL: upstream.URL + "/github", Auth: key}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddMCP("agentmail", mcp.Config{URL: upstream.URL + "/agentmail", Authentication: service.APIKey{Header: "X-API-Key", Source: service.Environment("EXAMPLE_UPSTREAM_KEY")}}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddMCP("notion", mcp.Config{URL: upstream.URL + "/notion", Authentication: key}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddMCP("local", mcp.Config{URL: upstream.URL + "/local", Authentication: service.NoAuth{}}); err != nil {
		t.Fatal(err)
	}

	openaiConfig := openai.Provider(openai.WithAuth(service.APIKey{Source: service.Environment("EXAMPLE_UPSTREAM_KEY")}))

	openaiConfig.BaseURL = upstream.URL + "/openai"
	if err := srv.AddProvider("openai", openaiConfig); err != nil {
		t.Fatal(err)
	}

	googleConfig := google.Provider(google.WithAuth(service.APIKey{Source: service.Environment("EXAMPLE_UPSTREAM_KEY")}))

	googleConfig.BaseURL = upstream.URL + "/google"
	if err := srv.AddProvider("google", googleConfig); err != nil {
		t.Fatal(err)
	}

	if err := registerClients(srv); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	done := make(chan struct{})

	var serveErr error

	go func() { defer close(done); serveErr = srv.Run(ctx) }()

	defer func() {
		cancel()
		<-done

		if serveErr != nil {
			t.Error(serveErr)
		}
	}()

	select {
	case <-srv.Ready():
	case <-done:
		t.Fatalf("startup failed: %v", serveErr)
	case <-ctx.Done():
		t.Fatal("server did not start")
	}

	t.Setenv("ALLOY_SERVER_URL", "http://"+srv.Addr())

	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}

	// Separate processes run concurrently, sharing permitted server-side services.
	t.Run("programs", func(t *testing.T) {
		for _, role := range []string{"openai-smoke-test", "inbox-review", "daily-brief"} {
			t.Run(role, func(t *testing.T) {
				t.Parallel()

				args := []string{"run", "-race", "./examples/native-connections/nodes/" + role}
				if role == "inbox-review" {
					args = append(args, "-summarize")
				}

				command := exec.CommandContext(ctx, "go", args...)
				command.Dir = root

				output, err := command.CombinedOutput()
				if err != nil {
					t.Fatalf("node failed: %v\n%s", err, output)
				}

				if role != "daily-brief" && !strings.Contains(string(output), "summary") {
					t.Fatalf("provider was not used: %s", output)
				}

				if strings.Contains(string(output), "test-upstream-key") {
					t.Fatal("node printed upstream credentials")
				}
			})
		}
	})

	for name, expected := range map[string]int32{"github": 1, "agentmail": 2, "notion": 2, "local": 0, "openai": 1, "google": 1} {
		if counts[name].Load() != expected {
			t.Errorf("%s: %d calls; want %d", name, counts[name].Load(), expected)
		}
	}

	// Metadata names cannot expand a token's grants; overlapping use is deliberate.
	for _, role := range []struct {
		token           string
		http            bool
		mcps, providers string
	}{
		{os.Getenv("ALLOY_OPENAI_TOKEN"), false, "", "openai"},
		{os.Getenv("ALLOY_INBOX_TOKEN"), false, "agentmail,notion", "google"},
		{os.Getenv("ALLOY_BRIEF_TOKEN"), true, "agentmail,notion", ""},
	} {
		n, err := node.New(node.Config{Name: "spoofed-other-node", ServerURL: "http://" + srv.Addr(), ClientToken: role.token})
		if err != nil {
			t.Fatal(err)
		}

		if _, err := n.HTTP(ctx, "github"); (err == nil) != role.http {
			t.Error("HTTP grants crossed roles")
		}

		for _, name := range []string{"agentmail", "notion", "local"} {
			if _, err := n.MCP(ctx, name); (err == nil) != strings.Contains(role.mcps, name) {
				t.Errorf("MCP grant mismatch for %s", name)
			}
		}

		for _, name := range []string{"openai", "google"} {
			if _, err := n.Provider(ctx, name); (err == nil) != strings.Contains(role.providers, name) {
				t.Errorf("provider grant mismatch for %s", name)
			}
		}

		if _, err := n.HTTP(ctx, "agentmail"); err == nil {
			t.Error("AgentMail remained an HTTP resource")
		}
	}
}
