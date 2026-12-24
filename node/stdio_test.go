package node_test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"alloy/mcp"
	"alloy/node"
	"alloy/server"
	"alloy/service"
	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Run this test binary as a real stdio server, with no dependency on local
// developer tools. Never let the Go test runner write to the protocol pipe.
func TestStdioChild(t *testing.T) {
	if os.Getenv("ALLOY_FIXTURE") != "child" {
		return
	}

	if os.Getenv("ALLOY_UNRELATED") != "" || os.Getenv("ALLOY_SOURCE") != "" {
		os.Exit(2)
	}

	if os.WriteFile("started", []byte(fmt.Sprint(os.Getpid())), 0600) != nil {
		os.Exit(3)
	}

	fmt.Fprintln(os.Stderr, "private diagnostic")

	if os.Getenv("MODE") == "malformed" {
		fmt.Println("not-json")
		os.Exit(1)
	}

	if os.Getenv("MODE") == "timeout" {
		time.Sleep(time.Minute)
		os.Exit(4)
	}

	s := native.NewServer(&native.Implementation{Name: "child", Version: "1"}, nil)
	native.AddTool(s, &native.Tool{Name: "echo"}, func(ctx context.Context, r *native.CallToolRequest, in struct {
		Text string `json:"text"`
	}) (*native.CallToolResult, any, error) {
		switch in.Text {
		case "progress":
			if err := r.Session.NotifyProgress(ctx, &native.ProgressNotificationParams{ProgressToken: r.Params.GetProgressToken(), Progress: 1}); err != nil {
				return nil, nil, err
			}
		case "sample":
			//lint:ignore SA1019 Exercise sampling on the stateful 2025-11-25 protocol.
			answer, err := r.Session.CreateMessage(ctx, &native.CreateMessageParams{MaxTokens: 8, Messages: []*native.SamplingMessage{{Role: "user", Content: &native.TextContent{Text: "hello"}}}})
			if err != nil {
				return nil, nil, err
			}

			in.Text = answer.Content.(*native.TextContent).Text
		case "ask":
			answer, err := r.Session.Elicit(ctx, &native.ElicitParams{Mode: "url", Message: "Approve?", URL: "https://example.org", ElicitationID: "test"})
			if err != nil {
				return nil, nil, err
			}

			in.Text = answer.Action
		case "crash":
			os.Exit(17)
		case "block":
			_ = os.WriteFile("blocking", nil, 0600)

			<-ctx.Done()

			_ = os.WriteFile("canceled", nil, 0600)

			return nil, nil, ctx.Err()
		}

		return &native.CallToolResult{Content: []native.Content{&native.TextContent{Text: in.Text}}}, nil, nil
	})
	s.AddResource(&native.Resource{URI: "notes://one", Name: "note"}, func(context.Context, *native.ReadResourceRequest) (*native.ReadResourceResult, error) {
		return &native.ReadResourceResult{Contents: []*native.ResourceContents{{URI: "notes://one", Text: "resource"}}}, nil
	})
	s.AddPrompt(&native.Prompt{Name: "hello"}, func(context.Context, *native.GetPromptRequest) (*native.GetPromptResult, error) {
		return &native.GetPromptResult{Messages: []*native.PromptMessage{{Role: "user", Content: &native.TextContent{Text: "prompt"}}}}, nil
	})
	_ = s.Run(context.Background(), &native.StdioTransport{})
	_ = os.WriteFile("stopped", nil, 0600)

	os.Exit(0)
}

func stdioConfig(t *testing.T) mcp.Config {
	t.Helper()

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("ALLOY_SOURCE", "child")
	t.Setenv("ALLOY_UNRELATED", "private")
	t.Setenv("GORACE", "atexit_sleep_ms=0")

	return mcp.Config{Command: exe, Args: []string{"-test.run=^TestStdioChild$"}, Cwd: t.TempDir(), Env: map[string]service.Source{"ALLOY_FIXTURE": service.Environment("ALLOY_SOURCE"), "GORACE": service.Environment("GORACE")}, MaxSessions: 1}
}

func bindStdio(t *testing.T, srv *server.Server, c mcp.Config) {
	t.Helper()

	if err := srv.AddMCP("child", c); err != nil {
		t.Fatal(err)
	}

	c.Args[0] = "-test.run=^NoTest$"
	delete(c.Env, "ALLOY_FIXTURE")

	if err := srv.AddClient("reader", server.Client{Token: clientToken, MCP: []string{"child"}}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddClient("other", server.Client{Token: strings.Repeat("z", 48), MCP: []string{"child"}}); err != nil {
		t.Fatal(err)
	}
}

func childConnection(t *testing.T, origin string) mcp.Connection {
	t.Helper()

	n, err := node.New(node.Config{Name: "app", ServerURL: origin, ClientToken: clientToken})
	if err != nil {
		t.Fatal(err)
	}

	c, err := n.MCP(t.Context(), "child")
	if err != nil {
		t.Fatal(err)
	}

	return c
}

func waitFile(t *testing.T, c mcp.Config, name string) {
	t.Helper()

	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if _, err := os.Stat(filepath.Join(c.Cwd, name)); err == nil {
			return
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("missing child marker: %s", name)
}

func TestStdioSession(t *testing.T) {
	c := stdioConfig(t)
	srv := server.New()
	bindStdio(t, srv, c)
	start(t, srv.Run, srv.Ready())
	conn := childConnection(t, "http://"+srv.Addr())

	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()

	request := func(token, id, method, body string) int {
		r, err := http.NewRequestWithContext(ctx, method, conn.URL(), strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}

		r.Header.Set("Content-Type", "application/json")

		if id != "" {
			r.Header.Set("Mcp-Session-Id", id)
		}

		resp, err := mcp.NewConnection(conn.URL(), token).HTTPClient().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()

		return resp.StatusCode
	}

	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","clientInfo":{"name":"x","version":"1"},"capabilities":{}}}`
	if request("wrong", "", "POST", init) != 401 || request(clientToken, "", "POST", `{"jsonrpc":"2.0","method":"tools/list","id":1}`) != 400 || request(clientToken, "", "POST", "{") != 400 {
		t.Fatal("invalid admission")
	}

	if _, err := os.Stat(filepath.Join(c.Cwd, "started")); !os.IsNotExist(err) {
		t.Fatal("started before initialization")
	}

	session, err := mcp.Connect(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	waitFile(t, c, "started")

	if session.ID() == "" || request(strings.Repeat("z", 48), session.ID(), "DELETE", "") != 404 || request(clientToken, "", "POST", init) != 503 {
		t.Fatal("session ownership or limit failed")
	}

	if tools, err := session.ListTools(ctx, nil); err != nil || len(tools.Tools) != 1 {
		t.Fatalf("tools: %v", err)
	}

	if res, err := session.ReadResource(ctx, &native.ReadResourceParams{URI: "notes://one"}); err != nil || res.Contents[0].Text != "resource" {
		t.Fatalf("resource: %v", err)
	}

	if p, err := session.GetPrompt(ctx, &native.GetPromptParams{Name: "hello"}); err != nil || p.Messages[0].Content.(*native.TextContent).Text != "prompt" {
		t.Fatalf("prompt: %v", err)
	}

	if err := session.Close(); err != nil {
		t.Fatal(err)
	}

	waitFile(t, c, "stopped")

	if request(clientToken, session.ID(), "DELETE", "") != 404 {
		t.Fatal("session survived delete")
	}
}

func TestStdioCallbacks(t *testing.T) {
	c := stdioConfig(t)
	srv := server.New()
	bindStdio(t, srv, c)
	start(t, srv.Run, srv.Ready())
	conn := childConnection(t, "http://"+srv.Addr())

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	progress := make(chan any, 1)
	client := native.NewClient(&native.Implementation{Name: "client", Version: "1"}, &native.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, r *native.ProgressNotificationClientRequest) {
			progress <- r.Params.ProgressToken
		},
		//lint:ignore SA1019 Exercise sampling on the stateful 2025-11-25 protocol.
		CreateMessageHandler: func(context.Context, *native.CreateMessageRequest) (*native.CreateMessageResult, error) {
			//lint:ignore SA1019 Exercise sampling on the stateful 2025-11-25 protocol.
			return &native.CreateMessageResult{Model: "fixture", Role: "assistant", Content: &native.TextContent{Text: "sampled"}}, nil
		},
		ElicitationHandler: func(context.Context, *native.ElicitRequest) (*native.ElicitResult, error) {
			return &native.ElicitResult{Action: "decline"}, nil
		},
		Capabilities: &native.ClientCapabilities{Elicitation: &native.ElicitationCapabilities{URL: &native.URLElicitationCapabilities{}}},
	})

	s, err := client.Connect(ctx, &native.StreamableClientTransport{Endpoint: conn.URL(), HTTPClient: conn.HTTPClient()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	res, err := s.CallTool(ctx, &native.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "ask"}})
	if err != nil || res.IsError || res.Content[0].(*native.TextContent).Text != "decline" {
		t.Fatalf("elicitation: %+v %v", res, err)
	}

	params := &native.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "progress"}}
	params.SetProgressToken("step")

	if _, err := s.CallTool(ctx, params); err != nil {
		t.Fatal(err)
	}

	select {
	case token := <-progress:
		if token != "step" {
			t.Fatal("progress token changed")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	res, err = s.CallTool(ctx, &native.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "sample"}})
	if err != nil || res.IsError || res.Content[0].(*native.TextContent).Text != "sampled" {
		t.Fatalf("sampling: %+v %v", res, err)
	}

	callCtx, stop := context.WithCancel(ctx)
	defer stop()

	done := make(chan error, 1)

	go func() {
		_, err := s.CallTool(callCtx, &native.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "block"}})
		done <- err
	}()

	waitFile(t, c, "blocking")
	// A second outstanding request must not wait for the blocked call.
	if _, err := s.ListTools(ctx, nil); err != nil {
		t.Fatal(err)
	}

	stop()

	if <-done == nil {
		t.Fatal("expected cancellation")
	}

	waitFile(t, c, "canceled")

	if !srv.RevokeClient("reader") {
		t.Fatal("revoke")
	}

	waitFile(t, c, "stopped")
}

func TestStdioRegistration(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	const url = "https://example.org/mcp"
	for _, cfg := range []mcp.Config{
		{},
		{URL: url, Command: exe},
		{URL: url, Auth: service.NoAuth{}, Args: []string{"extra"}},
		{URL: url, Auth: service.NoAuth{}, Env: map[string]service.Source{}},
		{URL: url, Auth: service.NoAuth{}, Cwd: t.TempDir()},
		{Command: exe, Auth: service.NoAuth{}},
		{Command: exe, Args: []string{"bad\x00arg"}},
		{Command: exe, Cwd: "relative"},
		{Command: exe, Env: map[string]service.Source{"X": service.Managed()}},
		{Command: exe, Env: map[string]service.Source{"X=Y": service.Environment("SECRET")}},
		{Command: exe, Env: map[string]service.Source{"X": service.Environment("")}},
		{Command: exe, MaxSessions: -1},
		{Command: exe, MaxConcurrentRequests: 1025},
		{Command: exe, MaxRequestBytes: -1},
		{Command: exe, Timeout: -1},
		{Command: exe, SessionTTL: -1},
		{Command: filepath.Join(t.TempDir(), "absent")},
	} {
		if err := server.New().AddMCP("test", cfg); err == nil {
			t.Errorf("invalid MCP accepted: %+v", cfg)
		}
	}
}

func TestStdioLifetime(t *testing.T) {
	for _, mode := range []string{"shutdown", "expiry", "client-expiry", "crash", "timeout", "missing-env", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			c := stdioConfig(t)
			t.Setenv("ALLOY_MODE", mode)

			c.Env["MODE"] = service.Environment("ALLOY_MODE")

			switch mode {
			case "expiry":
				c.SessionTTL = time.Second
			case "timeout":
				c.Timeout = 400 * time.Millisecond
			case "missing-env":
				c.Env["UNAVAILABLE"] = service.Environment("ALLOY_MISSING_STDIO_FIXTURE_KEY")
			}

			srv := server.New()
			if mode == "client-expiry" {
				if err := srv.AddMCP("child", c); err != nil {
					t.Fatal(err)
				}

				if err := srv.AddClient("reader", server.Client{Token: clientToken, MCP: []string{"child"}, ExpiresAt: time.Now().Add(2 * time.Second)}); err != nil {
					t.Fatal(err)
				}
			} else {
				bindStdio(t, srv, c)
			}

			stop := start(t, srv.Run, srv.Ready())

			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()

			conn := childConnection(t, "http://"+srv.Addr())
			s, err := mcp.Connect(ctx, conn)

			switch mode {
			case "timeout", "missing-env", "malformed":
				if err == nil || strings.Contains(err.Error(), "private diagnostic") {
					t.Fatal("expected sanitized startup failure")
				}

				if mode == "missing-env" {
					if _, err := os.Stat(filepath.Join(c.Cwd, "started")); !os.IsNotExist(err) {
						t.Fatal("missing binding still launched subprocess")
					}
				} else {
					waitFile(t, c, "started")
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			defer s.Close()

			switch mode {
			case "shutdown":
				stop()
			case "crash":
				_, err = s.CallTool(ctx, &native.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "crash"}})
				if err == nil || ctx.Err() != nil {
					t.Fatalf("child exit did not interrupt call: %v", err)
				}

				return
			}

			waitFile(t, c, "stopped")
		})
	}
}
