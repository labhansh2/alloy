// Command fixture runs account-free Go/TypeScript SDK interoperability tests.
// It owns only temporary stores and localhost listeners. Never use production tokens.
package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"

	"alloy/harness"
	amcp "alloy/mcp"
	"alloy/node"
	"alloy/provider"
	"alloy/server"
	"alloy/service"
	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	notes := native.NewServer(&native.Implementation{Name: "fixture-notes", Version: "1"}, nil)
	native.AddTool(notes, &native.Tool{Name: "read_note"}, func(_ context.Context, _ *native.CallToolRequest, _ struct{}) (*native.CallToolResult, any, error) {
		return &native.CallToolResult{Content: []native.Content{&native.TextContent{Text: "synthetic notebook"}}}, nil, nil
	})

	if len(os.Args) == 2 && os.Args[1] == "--stdio" {
		return notes.Run(context.Background(), &native.StdioTransport{})
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dir, err := os.MkdirTemp("", "alloy-ts-fixture-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	var streamCanceled, redirectHits, proxyHits, proxyCredentials atomic.Int32

	httpCases, err := loadHTTPFixture()
	if err != nil {
		return err
	}

	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirectHits.Add(1)
		w.WriteHeader(204)
	}))
	defer collector.Close()

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, collector.URL, http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()

	records := httptest.NewServer(httpCases.handler(collector.URL))
	defer records.Close()

	mcpHandler := native.NewStreamableHTTPHandler(func(*http.Request) *native.Server { return notes }, &native.StreamableHTTPOptions{JSONResponse: true})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-upstream-only" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Api-Key") != "" {
			http.Error(w, "credential boundary failed", 500)
			return
		}

		switch r.URL.Path {
		case "/mcp":
			mcpHandler.ServeHTTP(w, r)
		case "/provider/stream":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: first\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			streamCanceled.Add(1)
		case "/provider/rate-limit":
			http.Error(w, "fixture throttled", http.StatusTooManyRequests)
		case "/provider/redirect":
			http.Redirect(w, r, "/provider/responses", http.StatusFound)
		default:
			w.Header().Set("Set-Cookie", "upstream=private")
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"id":"resp_fixture","object":"response","created_at":1,"status":"completed","model":"fixture-model","output":[{"id":"msg_fixture","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"fixture reply","annotations":[]}]}]}`)
		}
	}))
	defer upstream.Close()

	tokens := map[string]string{}
	for _, name := range []string{"sender", "worker", "observer", "denied", "revoked", "go-revoked", "provider-only", "invalid", "control"} {
		tokens[name] = rand.Text() + rand.Text()
	}

	s := server.New()

	path := filepath.Join(dir, "events.sqlite")
	if err := s.SetEventStorePath(path); err != nil {
		return err
	}

	if err := os.Setenv("ALLOY_FIXTURE_UPSTREAM_KEY", "fixture-upstream-only"); err != nil {
		return err
	}

	if err := os.Setenv("ALLOY_FIXTURE_ARCHIVE_KEY", "fixture-archive-only"); err != nil {
		return err
	}

	auth := service.APIKey{Header: "Authorization", Source: service.Environment("ALLOY_FIXTURE_UPSTREAM_KEY")}

	httpNames := []string{"fixture", "inventory-archive"}
	if err := s.AddHTTP(httpNames[0], service.HTTP{BaseURL: records.URL + "/primary", Auth: auth}); err != nil {
		return err
	}

	archiveAuth := service.APIKey{Header: "X-Api-Key", Source: service.Environment("ALLOY_FIXTURE_ARCHIVE_KEY")}
	if err := s.AddHTTP(httpNames[1], service.HTTP{BaseURL: records.URL + "/archive", Auth: archiveAuth}); err != nil {
		return err
	}

	if err := s.AddProvider("fixture", provider.Config{HTTP: service.HTTP{BaseURL: upstream.URL + "/provider", Auth: auth}}); err != nil {
		return err
	}

	if err := s.AddMCP("notes", amcp.Config{URL: upstream.URL + "/mcp", Auth: auth}); err != nil {
		return err
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}

	if err := s.AddMCP("local-notes", amcp.Config{Command: exe, Args: []string{"--stdio"}}); err != nil {
		return err
	}

	if err := s.AddHarnessProfile("fixture", harness.Profile{Provider: "fixture", MCP: []string{"notes"}, Codex: &harness.CodexOptions{Model: "fixture-model", SandboxMode: "read-only"}}); err != nil {
		return err
	}

	subjects := []string{"input.v1", "offline.v1", "release.v1", "poison.v1", "boundary.v1"}

	clients := map[string]server.Client{
		"sender":        {Token: tokens["sender"], Events: server.EventGrants{Publish: subjects}},
		"worker":        {Token: tokens["worker"], HTTP: httpNames, Providers: []string{"fixture"}, MCP: []string{"notes", "local-notes"}, HarnessProfiles: []string{"fixture"}, Events: server.EventGrants{Publish: []string{"output.v1"}, Subscribe: subjects}},
		"observer":      {Token: tokens["observer"], Events: server.EventGrants{Subscribe: []string{"output.v1"}}},
		"denied":        {Token: tokens["denied"], HarnessProfiles: []string{"fixture"}},
		"revoked":       {Token: tokens["revoked"], HTTP: httpNames, Providers: []string{"fixture"}, Events: server.EventGrants{Publish: []string{"input.v1"}}},
		"go-revoked":    {Token: tokens["go-revoked"], HTTP: httpNames},
		"provider-only": {Token: tokens["provider-only"], Providers: httpNames[:1]},
	}
	for name, client := range clients {
		if err := s.AddClient(name, client); err != nil {
			return err
		}
	}

	serverCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan error, 1)

	go func() { done <- s.Run(serverCtx) }()

	select {
	case <-s.Ready():
	case err := <-done:
		return err
	case <-ctx.Done():
		return nil
	}

	defer func() { cancel(); <-done }()

	baseURL := "http://" + s.Addr()

	if err := httpCases.checkGo(ctx, s, baseURL, httpNames, tokens, collector.URL, redirect.URL); err != nil {
		return err
	}

	if redirectHits.Load() != 0 {
		return errors.New("unexpected credential collector request during Go HTTP test")
	}

	sender, err := node.New(node.Config{Name: "go-sender", ServerURL: baseURL, ClientToken: tokens["sender"]})
	if err != nil {
		return err
	}

	observer, err := node.New(node.Config{Name: "go-observer", ServerURL: baseURL, ClientToken: tokens["observer"]})
	if err != nil {
		return err
	}

	sub, err := observer.Subscribe(ctx, "go-results", "output.v1")
	if err != nil {
		return err
	}

	results := make(chan node.Event, 8)
	observerDone := make(chan error, 1)
	observerCtx, observerStop := context.WithCancel(ctx)

	go func() {
		observerDone <- sub.Run(observerCtx, func(_ context.Context, e node.Event) error {
			select {
			case results <- e:
				return nil
			case <-observerCtx.Done():
				return observerCtx.Err()
			}
		})
	}()

	defer func() { observerStop(); <-observerDone }()

	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()

	control := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+tokens["control"] {
			http.Error(w, "unauthorized fixture control", http.StatusUnauthorized)
			return
		}

		var result any

		switch r.URL.Path {
		case "/publish":
			id, err := sender.Publish(r.Context(), r.URL.Query().Get("subject"), map[string]any{
				"text": "from Go", "service": r.URL.Query().Get("service"),
			})
			if err != nil {
				http.Error(w, "fixture publication failed", 500)
				return
			}

			result = map[string]any{"id": id}
		case "/result":
			select {
			case event := <-results:
				result = map[string]any{"id": event.ID, "producer": event.Producer, "correlationId": event.CorrelationID, "causationId": event.CausationID, "payload": event.Payload}
			case <-r.Context().Done():
				return
			}
		case "/state":
			var state string
			if err := db.QueryRowContext(r.Context(), "SELECT state FROM deliveries d JOIN events e ON e.sequence=d.event_sequence WHERE e.id=? AND d.owner_key='scoped:worker'", r.URL.Query().Get("id")).Scan(&state); err != nil {
				if !errors.Is(err, sql.ErrNoRows) {
					http.Error(w, "fixture state read failed", 500)
					return
				}
			}

			result = map[string]any{"state": state}
		case "/revoke":
			result = map[string]any{"revoked": s.RevokeClient("revoked")}
		case "/metrics":
			result = map[string]any{
				"streamCanceled": streamCanceled.Load(), "redirectHits": redirectHits.Load(),
				"httpHits": httpCases.hits.Load(), "httpStreamCanceled": httpCases.streamCanceled.Load(),
				"proxyHits": proxyHits.Load(), "proxyCredentials": proxyCredentials.Load(),
			}
		default:
			http.NotFound(w, r)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	}))
	defer control.Close()

	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)

		if r.Header.Get("Authorization") == "Bearer "+tokens["worker"] {
			proxyCredentials.Add(1)
		}

		http.Error(w, "proxy must not receive Alloy credentials", http.StatusBadGateway)
	}))
	defer proxy.Close()

	if err := json.NewEncoder(os.Stdout).Encode(map[string]any{
		"serverURL": baseURL, "tokens": tokens, "httpNames": httpNames, "controlURL": control.URL,
		"collectorURL": collector.URL, "redirectURL": redirect.URL, "proxyURL": proxy.URL,
	}); err != nil {
		return err
	}

	<-ctx.Done()

	return nil
}
