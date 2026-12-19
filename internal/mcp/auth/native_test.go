package auth

import (
	"context"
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
		`{"jsonrpc":"2.0","id":{},"method":"initialize"}`,
		`{"jsonrpc":"2.0","id":1.5,"method":"initialize"}`,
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
	for _, status := range []int{http.StatusOK, http.StatusUnauthorized} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			m, store, _ := newTestManager(t)
			m.config.Store = nativeOAuthStore{store}
			n := &Native{store: store, oauth: m}

			admitted := make(chan struct{})
			release := make(chan struct{})
			outcome := make(chan error, 1)

			go func() {
				r := httptest.NewRequest("POST", m.endpoint, strings.NewReader(`{"jsonrpc":"2.0","id":"a","method":"initialize"}`))
				err := n.Authenticate(r)

				close(admitted)

				if err != nil {
					outcome <- err
					return
				}

				select {
				case <-release:
				case <-t.Context().Done():
					return
				}

				response := &http.Response{
					Request: r, StatusCode: status,
					Header: http.Header{"Content-Type": {"application/json"}},
					Body:   io.NopCloser(strings.NewReader(initializeResult)),
				}
				outcome <- n.ObserveResponse(response)
			}()

			<-admitted

			if err := n.Login(t.Context(), m.browser); err != nil {
				t.Fatal(err)
			}

			close(release)

			if err := <-outcome; !errors.Is(err, upstream.ErrUnavailable) {
				t.Fatal("stale response escaped after OAuth setup", err)
			}

			if state, err := n.Inspect(t.Context()); err != nil || state != "ready" {
				t.Fatal("concurrent OAuth setup was lost", state, err)
			}
		})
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
