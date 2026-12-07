package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"alloy/credentials"
	upstream "alloy/internal/http"
)

func TestNativeOAuthSetupAndRefresh(t *testing.T) {
	m, store, mock := newTestManager(t)
	m.config.Store = nativeOAuthStore{store}

	n := &Native{store: store, oauth: m}
	if state, err := n.Inspect(t.Context()); err != nil || state != "unknown" {
		t.Fatal(state, err)
	}

	if err := n.Login(t.Context(), m.browser); err != nil {
		t.Fatal(err)
	}

	if mock.registrations.Load() != 1 || mock.exchanges.Load() != 1 {
		t.Fatal("native setup did not use MCP discovery/registration")
	}

	if state, err := n.Inspect(t.Context()); err != nil || state != "ready" {
		t.Fatal(state, err)
	}

	if err := m.config.Store.WithRecord(t.Context(), func(record credentials.Record) error {
		saved, err := m.load(record)
		if err != nil {
			return err
		}
		saved.Token.Expiry = time.Now().Add(-time.Minute)
		return save(record, saved)
	}); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest("POST", m.endpoint, strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call"}`))
	if err := n.Authenticate(r); err != nil || r.Header.Get("Authorization") != "Bearer refreshed-access" || mock.refreshes.Load() != 1 {
		t.Fatal("native token rotation failed", err)
	}
	// A storage/backend failure must never reinterpret configured OAuth as public.
	store.failLoad = true

	r = httptest.NewRequest("POST", m.endpoint, strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"initialize"}`))
	if err := n.Authenticate(r); err == nil {
		t.Fatal("backend failure allowed anonymous initialization")
	}
}

func TestNativeOnlyAllowsOneUnambiguousInitialize(t *testing.T) {
	for _, body := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call"}`,
		`[{"jsonrpc":"2.0","id":1,"method":"initialize"}]`,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","method":"tools/call"}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","method":"initialize"}`,
		`{"jsonrpc":"2.0","method":"initialize"}`,
		`{"jsonrpc":"2.0","id":null,"method":"initialize"}`,
		`{"jsonrpc":"1.0","id":1,"method":"initialize"}`,
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}{}`,
	} {
		r := httptest.NewRequest("POST", "https://example.com/mcp", strings.NewReader(body))
		if initialization(r) != nil {
			t.Errorf("unsafe probe accepted: %s", body)
		}
	}

	for _, method := range []string{"GET", "DELETE"} {
		r := httptest.NewRequest(method, "https://example.com/mcp", nil)
		if initialization(r) != nil {
			t.Fatal("non-initialization allowed")
		}
	}

	for _, header := range []string{"Mcp-Method", "Mcp-Name", "Mcp-Param-name"} {
		r := httptest.NewRequest("POST", "https://example.com/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
		r.Header.Set(header, "tools/call")

		if initialization(r) != nil {
			t.Fatal("conflicting operation headers accepted", header)
		}
	}
}

func TestNativeResponseCannotOverwriteConcurrentSetup(t *testing.T) {
	store := &memoryStore{}

	n, err := NewNative(Config{URL: "https://example.com/mcp", Store: store})
	if err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest("POST", "https://example.com/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	if err := n.Authenticate(r); err != nil {
		t.Fatal(err)
	}

	current, _ := json.Marshal(nativeRecord{Version: 1, Mode: "oauth"})
	store.data = current

	response := &http.Response{Request: r, StatusCode: 401, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}
	if err := n.ObserveResponse(response); !errors.Is(err, upstream.ErrUnavailable) {
		t.Fatal("stale response overwrote setup", err)
	}

	if !bytes.Equal(store.data, current) {
		t.Fatal("concurrent record changed")
	}
}

func TestPublicInitializationPreservesLargeSSEAndRejectsErrors(t *testing.T) {
	data := `{"jsonrpc":"2.0","id":"a","result":{"protocolVersion":"2025-11-25","capabilities":{},"serverInfo":{"name":"` + strings.Repeat("x", 6000) + `","version":"1"}}}`
	wire := "event: message\ndata: " + data + "\n\n"

	response := &http.Response{Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(wire))}
	if !publicInitialization(response, json.RawMessage(`"a"`)) {
		t.Fatal("large SSE initialize rejected")
	}

	replayed, _ := io.ReadAll(response.Body)
	if string(replayed) != wire {
		t.Fatal("SSE framing changed")
	}

	for _, invalid := range []string{
		`{"jsonrpc":"2.0","id":"a","error":{"code":-1}}`,
		`{"jsonrpc":"2.0","id":"other","result":{"protocolVersion":"v","capabilities":{},"serverInfo":{"name":"a"}}}`,
		`{"message":"HTTP 200 is not enough"}`,
	} {
		r := &http.Response{Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(invalid))}
		if publicInitialization(r, json.RawMessage(`"a"`)) {
			t.Fatal("invalid public proof accepted")
		}
	}
}

func TestMCPBrowserInteractionFailureCancelsWithoutLoggingURL(t *testing.T) {
	m, _, _ := newTestManager(t)
	logs := 0
	m.output = func(string) { logs++ }

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	err := m.LoginWithBrowser(ctx, func(context.Context, string) error { return upstream.ErrLoginRequired })
	if !errors.Is(err, upstream.ErrLoginRequired) || ctx.Err() != nil || logs != 0 {
		t.Fatal("browser refusal was not bounded/private", err, logs)
	}
}
