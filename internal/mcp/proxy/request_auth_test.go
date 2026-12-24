package proxy

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestAuthenticationPreservesMCPRequestMetadata(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*http.Request)
	}{
		{"session value", func(r *http.Request) { r.Header.Set(sessionHeader, "synthetic-id") }},
		{"session alias", func(r *http.Request) { r.Header["mCP-sEssion-iD"] = []string{"synthetic-id"} }},
		{"session removed", func(r *http.Request) { r.Header.Del(sessionHeader) }},
		{"version removed", func(r *http.Request) { r.Header.Del("Mcp-Protocol-Version") }},
		{"parameter introduced", func(r *http.Request) { r.Header.Set("Mcp-Param-New", "synthetic-value") }},
		{"parameter changed in place", func(r *http.Request) { r.Header.Values("Mcp-Param-Test")[0] = "synthetic-value" }},
		{"native method changed", func(r *http.Request) { r.Header.Set("Mcp-Method", "synthetic-method") }},
		{"native name changed", func(r *http.Request) { r.Header.Set("Mcp-Name", "synthetic-name") }},
		{"event ID changed", func(r *http.Request) { r.Header.Set("Last-Event-ID", "synthetic-event") }},
		{"accept changed", func(r *http.Request) { r.Header.Set("Accept", "application/json") }},
		{"HTTP method changed", func(r *http.Request) { r.Method = http.MethodDelete }},
		{"length", func(r *http.Request) { r.ContentLength++ }},
		{"transfer encoding", func(r *http.Request) { r.TransferEncoding = []string{"chunked"} }},
		{"trailer", func(r *http.Request) { r.Trailer = http.Header{"X-Test": {"secret"}} }},
		{"query credential", func(r *http.Request) { r.URL.RawQuery = "key=synthetic" }},
		{"empty query", func(r *http.Request) { r.URL.ForceQuery = true }},
		{"host override", func(r *http.Request) { r.Host = "other.example" }},
		{"destination encoding changed", func(r *http.Request) { r.URL.RawPath = "/%6eative" }},
		{"protocol control introduced", func(r *http.Request) { r.Header.Set("Connection", "Mcp-Session-Id") }},
		{"forwarding metadata introduced", func(r *http.Request) { r.Header.Set("X-Forwarded-Port", "synthetic-value") }},
	} {
		for _, state := range []string{"sessionless", "established"} {
			if state == "sessionless" && tc.name == "session removed" {
				continue
			}

			t.Run(tc.name+"/"+state, func(t *testing.T) {
				var calls atomic.Int32

				applyMutation := false
				g := gateway(t, func(w http.ResponseWriter, _ *http.Request) {
					calls.Add(1)
					w.Header().Set(sessionHeader, "native-id")
				}, func(c *Config) {
					c.Auth = func(r *http.Request) error {
						if applyMutation {
							tc.mutate(r)
						}

						return nil
					}
				})

				var sessionID string

				if state == "established" {
					first := exchange(g, "alice", http.MethodPost, "", "")
					sessionID = first.Header().Get(sessionHeader)

					if first.Code != 200 || sessionID == "" {
						t.Fatal("could not establish a session")
					}
				}

				before := calls.Load()
				applyMutation = true
				r := httptest.NewRequest(http.MethodGet, "/gateway", nil)
				r.Header.Set("Mcp-Protocol-Version", "2025-11-25")
				r.Header.Set("Accept", "text/event-stream")
				r.Header.Set("Mcp-Param-Test", "client-value")
				r.Header.Set("Mcp-Method", "tools/call")
				r.Header.Set("Mcp-Name", "client-tool")
				r.Header.Set("Last-Event-ID", "client-event")

				if sessionID != "" {
					r.Header.Set(sessionHeader, sessionID)
				}

				w := httptest.NewRecorder()
				g.ServeHTTP(w, r, Owner{Key: "alice"})

				if w.Code != http.StatusBadGateway || w.Body.String() != "MCP upstream request failed\n" || calls.Load() != before {
					t.Fatalf("mutation was not rejected before transport: status %d, upstream calls %d", w.Code, calls.Load()-before)
				}
			})
		}
	}
}
