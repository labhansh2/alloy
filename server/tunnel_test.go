package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"alloy/mcp"
	"alloy/node"
	"alloy/provider"
	"alloy/tunnel"

	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

type fakeTunnel struct {
	url  string
	done chan struct{}
	once sync.Once
	err  error
}

func (f *fakeTunnel) URL() string    { return f.url }
func (f *fakeTunnel) Wait() error    { <-f.done; return f.err }
func (f *fakeTunnel) Close() error   { f.stop(nil); return nil }
func (f *fakeTunnel) stop(err error) { f.once.Do(func() { f.err = err; close(f.done) }) }

func runTunnelServer(t *testing.T, srv *Server) (context.CancelFunc, <-chan error) {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)

	go func() { done <- srv.Run(ctx) }()

	t.Cleanup(cancel)

	return cancel, done
}

func awaitTunnelStop(t *testing.T, done <-chan error) error {
	t.Helper()

	select {
	case err := <-done:
		return err
	case <-time.After(8 * time.Second):
		t.Fatal("server and tunnel did not stop")
		return nil
	}
}

func TestTunnelExposesOnlyAuthorizedNativeMCP(t *testing.T) {
	for _, jsonResponse := range []bool{false, true} {
		t.Run(fmt.Sprintf("json=%v", jsonResponse), func(t *testing.T) { testTunnelNativeMCP(t, jsonResponse) })
	}
}

func testTunnelNativeMCP(t *testing.T, jsonResponse bool) {
	upstream := native.NewServer(&native.Implementation{Name: "upstream", Version: "1"}, nil)
	native.AddTool(upstream, &native.Tool{Name: "echo"}, func(_ context.Context, _ *native.CallToolRequest, input struct {
		Text string `json:"text"`
	}) (*native.CallToolResult, any, error) {
		return &native.CallToolResult{Content: []native.Content{&native.TextContent{Text: input.Text}}}, nil, nil
	})

	handler := native.NewStreamableHTTPHandler(func(*http.Request) *native.Server { return upstream }, &native.StreamableHTTPOptions{JSONResponse: jsonResponse})

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer upstream-secret" {
			t.Error("tunnel leaked caller authority")
		}

		handler.ServeHTTP(w, r)
	}))
	defer remote.Close()

	srv := New()

	auth, _ := provider.BearerToken("upstream-secret")
	if err := srv.AddMCP("notes", mcp.Config{URL: remote.URL, Auth: auth}); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddProvider("models", provider.Config{BaseURL: remote.URL, Auth: auth}); err != nil {
		t.Fatal(err)
	}

	const token = "tunnel-test-client-token-0123456789abcdef"
	if err := srv.AddClient("app", Client{Token: token, MCP: []string{"notes"}, Providers: []string{"models"}}); err != nil {
		t.Fatal(err)
	}

	fake := &fakeTunnel{url: "https://alloy.example.test", done: make(chan struct{})}
	targets := make(chan string, 1)

	if err := srv.EnableTunnel(func(ctx context.Context, target string) (tunnel.Session, error) { targets <- target; return fake, nil }); err != nil {
		t.Fatal(err)
	}

	if srv.TunnelURL() != "" {
		t.Fatal("configuration performed startup")
	}

	if _, err := srv.PublicMCPURL("notes"); err == nil {
		t.Fatal("unpublished endpoint was returned")
	}

	cancel, done := runTunnelServer(t, srv)

	var target string
	select {
	case target = <-targets:
	case <-time.After(3 * time.Second):
		t.Fatal("opener was not called")
	}

	select {
	case <-srv.TunnelReady():
	case <-time.After(3 * time.Second):
		t.Fatal("tunnel was not ready")
	}

	if srv.TunnelURL() != fake.url {
		t.Fatal("published origin was not retained")
	}

	select {
	case <-srv.Ready():
	case <-time.After(3 * time.Second):
		t.Fatal("local listener was not ready")
	}

	n, err := node.New(node.Config{Name: "app", ServerURL: "http://" + srv.Addr(), ClientToken: token})
	if err != nil {
		t.Fatal(err)
	}

	publicConnection, err := n.PublicMCP(context.Background(), "notes")
	if err != nil || publicConnection.URL() != fake.url+"/v1/mcp/notes/http" || publicConnection.Token() != token {
		t.Fatalf("node public MCP discovery failed: %v", err)
	}

	localConnection, err := n.MCP(context.Background(), "notes")
	if err != nil || localConnection.URL() != "http://"+srv.Addr()+"/v1/mcp/notes/http" {
		t.Fatalf("local MCP discovery changed: %v", err)
	}

	if _, err := n.PublicMCP(context.Background(), "missing"); err == nil {
		t.Fatal("public discovery bypassed MCP grant")
	}

	if endpoint, err := srv.PublicMCPURL("notes"); err != nil || endpoint != fake.url+"/v1/mcp/notes/http" {
		t.Fatalf("public endpoint: %s, %v", endpoint, err)
	}

	if _, err := srv.PublicMCPURL("missing"); err == nil {
		t.Fatal("unregistered endpoint was returned")
	}

	if target == "http://"+srv.Addr() {
		t.Fatal("tunnel exposes the whole local listener")
	}

	httpClient := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: time.Second}
	defer httpClient.CloseIdleConnections()

	for _, test := range []struct {
		path, token string
		status      int
	}{
		{"/health", token, 404}, {"/alloy/node", token, 404}, {"/alloy/providers/models", token, 404},
		{"/alloy/providers/models/http/responses", token, 404}, {"/v1/mcp/notes", "", 401},
		{"/v1/mcp/notes", "unknown", 401}, {"/v1/mcp/missing", token, 403}, {"/v1/mcp/notes", token, 204},
	} {
		r, _ := http.NewRequest("GET", target+test.path, nil)
		if test.token != "" {
			r.Header.Set("Authorization", "Bearer "+test.token)
		}

		response, err := httpClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}

		_ = response.Body.Close()
		if response.StatusCode != test.status {
			t.Errorf("%s: HTTP %d, want %d", test.path, response.StatusCode, test.status)
		}
	}

	connection := mcp.NewConnection(target+"/v1/mcp/notes/http", token)
	client := native.NewClient(&native.Implementation{Name: "remote-client", Version: "1"}, nil)

	ctx, timeout := context.WithTimeout(context.Background(), 5*time.Second)
	defer timeout()

	session, err := client.Connect(ctx, &native.StreamableClientTransport{Endpoint: connection.URL(), HTTPClient: connection.HTTPClient(), DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}

	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 1 {
		t.Fatalf("native tool discovery: %v", err)
	}

	result, err := session.CallTool(ctx, &native.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "native through tunnel"}})
	if err != nil || result.IsError || result.Content[0].(*native.TextContent).Text != "native through tunnel" {
		t.Fatalf("native tool call: %v", err)
	}

	if err := session.Close(); err != nil {
		t.Fatal(err)
	}

	if !srv.RevokeClient("app") {
		t.Fatal("revocation failed")
	}

	if _, err := n.PublicMCP(context.Background(), "notes"); err == nil {
		t.Fatal("public discovery bypassed revocation")
	}

	r, _ := http.NewRequest("GET", target+"/v1/mcp/notes", nil)
	r.Header.Set("Authorization", "Bearer "+token)

	response, err := httpClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}

	_ = response.Body.Close()
	if response.StatusCode != 401 {
		t.Fatal("tunnel bypassed client revocation")
	}

	cancel()

	if err := awaitTunnelStop(t, done); err != nil {
		t.Fatal(err)
	}

	select {
	case <-fake.done:
	default:
		t.Fatal("tunnel was not closed")
	}

	if response, err := httpClient.Get(target + "/v1/mcp/notes"); err == nil {
		response.Body.Close()
		t.Fatal("public ingress survived shutdown")
	}
}

func TestTunnelFailureStopsLocalServer(t *testing.T) {
	srv := New()
	if err := srv.AddMCP("notes", mcp.Config{URL: "https://example.com/mcp", Auth: func(*http.Request) error { return nil }}); err != nil {
		t.Fatal(err)
	}

	fake := &fakeTunnel{url: "https://alloy.example.test", done: make(chan struct{})}

	if err := srv.EnableTunnel(func(context.Context, string) (tunnel.Session, error) { return fake, nil }); err != nil {
		t.Fatal(err)
	}

	_, done := runTunnelServer(t, srv)
	select {
	case <-srv.Ready():
	case <-time.After(3 * time.Second):
		t.Fatal("local server did not start")
	}

	select {
	case <-srv.TunnelReady():
	case <-time.After(3 * time.Second):
		t.Fatal("tunnel did not start")
	}

	want := errors.New("provider disconnected")
	fake.stop(want)

	if err := awaitTunnelStop(t, done); !errors.Is(err, want) {
		t.Fatalf("tunnel failure lost: %v", err)
	}

	conn, err := net.DialTimeout("tcp", srv.Addr(), time.Second)
	if err == nil {
		_ = conn.Close()

		t.Fatal("local listener survived tunnel failure")
	}
}

func TestTunnelStartupFailureAndCancellation(t *testing.T) {
	for _, mode := range []string{"failure", "insecure", "nil-session", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			srv := New()
			_ = srv.AddMCP("notes", mcp.Config{URL: "https://example.com/mcp", Auth: func(*http.Request) error { return nil }})
			fake := &fakeTunnel{url: "http://insecure.example", done: make(chan struct{})}
			opened := make(chan struct{})
			_ = srv.EnableTunnel(func(ctx context.Context, _ string) (tunnel.Session, error) {
				close(opened)

				switch mode {
				case "failure":
					return nil, errors.New("start failed")
				case "insecure":
					return fake, nil
				case "nil-session":
					return nil, nil
				default:
					<-ctx.Done()
					return nil, ctx.Err()
				}
			})
			cancel, done := runTunnelServer(t, srv)

			select {
			case <-opened:
			case <-time.After(3 * time.Second):
				t.Fatal("tunnel did not start")
			}

			if mode == "cancel" {
				cancel()
			}

			err := awaitTunnelStop(t, done)
			if (err == nil) != (mode == "cancel") {
				t.Fatalf("unexpected startup result: %v", err)
			}

			select {
			case <-srv.TunnelReady():
				t.Fatal("unsuccessful tunnel reported ready")
			default:
			}

			if srv.TunnelURL() != "" {
				t.Fatal("invalid public URL published")
			}

			if mode == "insecure" {
				select {
				case <-fake.done:
				default:
					t.Fatal("invalid tunnel leaked")
				}
			}
		})
	}
}

func TestTunnelConfigurationAndPreflight(t *testing.T) {
	srv := New()
	if err := srv.EnableTunnel(nil); err == nil {
		t.Fatal("nil opener accepted")
	}

	called := false

	open := func(context.Context, string) (tunnel.Session, error) {
		called = true
		return nil, errors.New("unexpected startup")
	}
	if err := srv.EnableTunnel(open); err != nil {
		t.Fatal(err)
	}

	if err := srv.EnableTunnel(open); err == nil {
		t.Fatal("multiple tunnels accepted")
	}

	if called {
		t.Fatal("configuration started the tunnel")
	}

	if err := srv.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "registered MCP") {
		t.Fatalf("empty public surface admitted: %v", err)
	}

	if called {
		t.Fatal("empty configuration opened a tunnel")
	}

	if err := srv.EnableTunnel(open); err == nil {
		t.Fatal("late configuration accepted")
	}

	blocked := New()
	_ = blocked.AddMCP("notes", mcp.Config{URL: "https://example.com/mcp", Auth: func(*http.Request) error { return nil }, CheckAuth: func(context.Context) error { return fmt.Errorf("credentials required") }})

	_ = blocked.EnableTunnel(open)
	if err := blocked.Run(context.Background()); err == nil {
		t.Fatal("preflight failure ignored")
	}

	if called {
		t.Fatal("preflight failure opened a tunnel")
	}

	select {
	case <-New().TunnelReady():
		t.Fatal("disabled tunnel is ready")
	default:
	}
}

var _ tunnel.Session = (*fakeTunnel)(nil)

func TestTunnelShutdownCancelsActiveStream(t *testing.T) {
	upstreamCanceled := make(chan struct{})

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: message\ndata: {}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(upstreamCanceled)
	}))
	defer remote.Close()

	srv := New()
	_ = srv.AddMCP("notes", mcp.Config{URL: remote.URL, Auth: func(*http.Request) error { return nil }})

	const token = "streaming-tunnel-client-token-0123456789abcdef"

	_ = srv.AddClient("app", Client{Token: token, MCP: []string{"notes"}})
	fake := &fakeTunnel{url: "https://alloy.example.test", done: make(chan struct{})}
	targets := make(chan string, 1)
	_ = srv.EnableTunnel(func(_ context.Context, target string) (tunnel.Session, error) { targets <- target; return fake, nil })
	cancel, done := runTunnelServer(t, srv)

	var target string
	select {
	case target = <-targets:
	case <-time.After(3 * time.Second):
		t.Fatal("tunnel did not start")
	}

	client := mcp.NewConnection(target+"/v1/mcp/notes/http", token).HTTPClient()
	defer client.CloseIdleConnections()

	ctx, timeout := context.WithTimeout(context.Background(), 5*time.Second)
	defer timeout()

	r, _ := http.NewRequestWithContext(ctx, "POST", target+"/v1/mcp/notes/http", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"test"}`))
	r.Header.Set("Accept", "text/event-stream")

	response, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	buffer := make([]byte, len("event: message\ndata: {}\n\n"))
	if _, err := io.ReadFull(response.Body, buffer); err != nil {
		t.Fatal(err)
	}

	cancel()

	if err := awaitTunnelStop(t, done); err != nil {
		t.Fatal(err)
	}

	select {
	case <-upstreamCanceled:
	case <-time.After(time.Second):
		t.Fatal("tunnel stream outlived server shutdown")
	}
}
