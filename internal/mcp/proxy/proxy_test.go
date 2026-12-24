package proxy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func gateway(t *testing.T, handler http.HandlerFunc, configure func(*Config)) *Gateway {
	t.Helper()

	upstream := httptest.NewServer(handler)
	t.Cleanup(upstream.Close)

	config := Config{URL: upstream.URL + "/native", Auth: func(r *http.Request) error {
		r.Header.Set("Authorization", "Bearer upstream")
		return nil
	}}
	if configure != nil {
		configure(&config)
	}

	g, err := New(config)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(g.Close)

	return g
}

func exchange(g *Gateway, owner, method, id, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/gateway", strings.NewReader(body))
	if id != "" {
		r.Header.Set(sessionHeader, id)
	}

	w := httptest.NewRecorder()
	g.ServeHTTP(w, r, Owner{Key: owner})

	return w
}

func TestSessionIsolationAndNativeForwarding(t *testing.T) {
	const message = `{"jsonrpc":"2.0","id":7,"method":"future/extension","params":{"native":true}}`

	var calls atomic.Int32

	g := gateway(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		if r.URL.Path != "/native" || r.Header.Get("Authorization") != "Bearer upstream" {
			t.Error("wrong endpoint/auth")
		}

		for _, key := range []string{"Cookie", "X-Api-Key", "Forwarded", "X-Forwarded-For"} {
			if r.Header.Get(key) != "" {
				t.Errorf("leaked %s", key)
			}
		}

		if id := r.Header.Get(sessionHeader); id != "" && id != "upstream-session" {
			t.Errorf("incorrect upstream session: %q", id)
		}

		if r.Method == http.MethodPost {
			data, _ := io.ReadAll(r.Body)
			if string(data) != message || r.Header.Get("Mcp-Protocol-Version") != "future-version" {
				t.Error("native message/version changed")
			}

			if r.Header.Get("Mcp-Method") != "future/extension" || r.Header.Get("Mcp-Name") != "native-name" || r.Header.Get("Mcp-Param-Region") != "test-region" {
				t.Error("native MCP method/name/parameter headers were lost")
			}
		}

		w.Header().Set(sessionHeader, "upstream-session")
		w.Header().Set("Set-Cookie", "secret=cookie")
		w.Header().Set("WWW-Authenticate", "secret")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, message)
	}, nil)
	r := httptest.NewRequest(http.MethodPost, "/gateway", strings.NewReader(message))
	r.Header.Set("Authorization", "Bearer alloy-secret")
	r.Header.Set("Mcp-Protocol-Version", "future-version")
	r.Header.Set("Mcp-Method", "future/extension")
	r.Header.Set("Mcp-Name", "native-name")
	r.Header.Set("Mcp-Param-Region", "test-region")
	r.Header.Set("Cookie", "secret=local")
	r.Header.Set("X-Api-Key", "local-key")
	r.Header.Set("Forwarded", "for=client")

	w := httptest.NewRecorder()
	g.ServeHTTP(w, r, Owner{Key: "alice"})

	id := w.Header().Get(sessionHeader)
	if w.Code != 200 || id == "" || id == "upstream-session" || w.Body.String() != message {
		t.Fatalf("bad native response: %d %s", w.Code, w.Body)
	}

	if w.Header().Get("Set-Cookie") != "" || w.Header().Get("WWW-Authenticate") != "" {
		t.Fatal("upstream credentials leaked")
	}

	if w := exchange(g, "bob", "GET", id, ""); w.Code != 404 {
		t.Fatal("cross-client session accepted")
	}

	if w := exchange(g, "alice", "GET", "upstream-session", ""); w.Code != 404 {
		t.Fatal("upstream session ID accepted downstream")
	}

	if calls.Load() != 1 {
		t.Fatal("denied requests reached upstream")
	}

	if w := exchange(g, "alice", "GET", id, ""); w.Code != 200 || w.Header().Get(sessionHeader) != id {
		t.Fatal("owned session failed")
	}

	if w := exchange(g, "alice", "DELETE", id, ""); w.Code != 200 {
		t.Fatal("delete failed")
	}

	if w := exchange(g, "alice", "GET", id, ""); w.Code != 404 {
		t.Fatal("deleted session survived")
	}
}

func TestSessionLimitsExpiryAndInvalidation(t *testing.T) {
	g := gateway(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(sessionHeader) != "" {
			w.WriteHeader(404)
			return
		}

		w.Header().Set(sessionHeader, "upstream")
	}, func(c *Config) { c.MaxSessions = 1 })

	id := exchange(g, "alice", "POST", "", "").Header().Get(sessionHeader)
	if w := exchange(g, "bob", "POST", "", ""); w.Code != 503 {
		t.Fatal("session limit not enforced")
	}

	if w := exchange(g, "alice", "GET", id, ""); w.Code != 404 {
		t.Fatal("upstream error lost")
	}

	second := exchange(g, "alice", "POST", "", "")
	if second.Code != 200 {
		t.Fatal("upstream 404 did not reclaim mapping")
	}

	g.mu.Lock()

	for key, s := range g.sessions {
		s.expires = time.Now().Add(-time.Second)
		g.sessions[key] = s
	}

	g.mu.Unlock()

	if w := exchange(g, "bob", "POST", "", ""); w.Code != 200 {
		t.Fatal("expired mappings not reclaimed")
	}

	if w := exchange(g, "alice", "GET", second.Header().Get(sessionHeader), ""); w.Code != 404 {
		t.Fatal("expired session accepted")
	}
}

func TestTransportLimitsAndSanitizedFailures(t *testing.T) {
	for _, status := range []int{301, 302, 307, 308, 401} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			g := gateway(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", "https://secret.example")
				w.WriteHeader(status)
			}, nil)
			if w := exchange(g, "alice", "POST", "", ""); w.Code != 502 || strings.Contains(w.Body.String(), "secret") {
				t.Fatal("unsafe upstream response")
			}
		})
	}

	var calls atomic.Int32

	g := gateway(t, func(http.ResponseWriter, *http.Request) { calls.Add(1) }, func(c *Config) { c.MaxRequestBytes = 4 })
	if w := exchange(g, "alice", "POST", "", "12345"); w.Code != 413 {
		t.Fatal("body bound missing")
	}

	for _, method := range []string{"CONNECT", "PUT", "PATCH"} {
		if w := exchange(g, "alice", method, "", ""); w.Code != 400 {
			t.Fatal("unsupported method accepted")
		}
	}

	for _, target := range []string{"/gateway?token=secret", "/gateway?"} {
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("POST", target, nil), Owner{Key: "alice"})

		if w.Code != 400 {
			t.Fatal("query accepted")
		}
	}

	if calls.Load() != 0 {
		t.Fatal("invalid requests reached upstream")
	}

	g = gateway(t, func(http.ResponseWriter, *http.Request) { t.Error("failed authentication reached upstream") }, func(c *Config) {
		c.Auth = func(*http.Request) error { return errors.New("secret") }
	})
	if w := exchange(g, "alice", "POST", "", ""); w.Code != 502 || strings.Contains(w.Body.String(), "secret") {
		t.Fatal("auth error leaked")
	}
}

func TestStreamingConcurrencyAndCancellation(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	g := gateway(t, func(w http.ResponseWriter, r *http.Request) {
		defer close(stopped)

		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: native\n\n")
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
	}, func(c *Config) { c.MaxConcurrentRequests = 1 })

	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { g.ServeHTTP(w, r, Owner{Key: "alice"}) }))
	defer local.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	r, _ := http.NewRequestWithContext(ctx, "GET", local.URL, nil)

	response, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	data := make([]byte, len("data: native\n\n"))
	if _, err := io.ReadFull(response.Body, data); err != nil {
		t.Fatal(err)
	}

	<-started

	if w := exchange(g, "alice", "POST", "", ""); w.Code != 503 {
		t.Fatal("stream did not count toward concurrency limit")
	}

	cancel()

	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("client cancellation did not propagate")
	}
}

func TestConfigValidation(t *testing.T) {
	for _, target := range []string{"", "http://example.com/mcp", "https://user:password@example.com/mcp", "https://example.com/mcp?key=secret", "https://example.com/mcp#fragment", "https://example.com/../mcp", "https://example.com/%252e/mcp"} {
		if _, err := New(Config{URL: target, Auth: func(*http.Request) error { return nil }}); err == nil {
			t.Errorf("invalid URL accepted: %s", target)
		}
	}

	if _, err := New(Config{URL: "https://example.com/mcp"}); err == nil {
		t.Fatal("implicit unauthenticated upstream accepted")
	}

	for _, configure := range []func(*Config){
		func(c *Config) { c.Timeout = -1 }, func(c *Config) { c.MaxRequestBytes = -1 },
		func(c *Config) { c.MaxConcurrentRequests = -1 }, func(c *Config) { c.MaxSessions = -1 }, func(c *Config) { c.SessionTTL = -1 },
	} {
		config := Config{URL: "https://example.com/mcp", Auth: func(*http.Request) error { return nil }}
		configure(&config)

		if _, err := New(config); err == nil {
			t.Fatal("negative limit accepted")
		}
	}
}

func TestSessionHeadersAndResumption(t *testing.T) {
	var calls atomic.Int32

	g := gateway(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		if r.Header.Get(sessionHeader) == "" {
			w.Header().Set(sessionHeader, "upstream")
			return
		}

		if r.Header.Get("Last-Event-Id") != "native-event-42" {
			t.Error("SSE resume header was lost")
		}

		w.Header().Set(sessionHeader, "unexpected-change")
	}, nil)

	id := exchange(g, "alice", "POST", "", "").Header().Get(sessionHeader)
	for _, ids := range [][]string{{""}, {"bad session"}, {id, id}, {strings.Repeat("a", 1025)}} {
		r := httptest.NewRequest("GET", "/gateway", nil)
		r.Header[sessionHeader] = ids
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r, Owner{Key: "alice"})

		if w.Code != 400 {
			t.Fatal("invalid session header accepted")
		}
	}

	if calls.Load() != 1 {
		t.Fatal("invalid session header reached upstream")
	}

	r := httptest.NewRequest("GET", "/gateway", nil)
	r.Header.Set(sessionHeader, id)
	r.Header.Set("Last-Event-Id", "native-event-42")

	w := httptest.NewRecorder()
	g.ServeHTTP(w, r, Owner{Key: "alice"})

	if w.Code != 502 || w.Header().Get(sessionHeader) != "" {
		t.Fatal("upstream session mutation did not fail closed")
	}
}

func TestNativeNonRedirectStatusAndTimeout(t *testing.T) {
	g := gateway(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotModified) }, nil)
	if w := exchange(g, "alice", "GET", "", ""); w.Code != http.StatusNotModified {
		t.Fatal("304 was treated as a redirect")
	}

	g = gateway(t, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}, func(c *Config) { c.Timeout = 20 * time.Millisecond })
	if w := exchange(g, "alice", "POST", "", ""); w.Code != 502 {
		t.Fatal("request deadline not enforced")
	}
}

func TestPendingInitializationReservesSessionBeforeUpload(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})

	var attempts atomic.Int32

	g := gateway(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(sessionHeader, "native")
	}, func(c *Config) {
		c.MaxSessions = 1
		c.MaxConcurrentRequests = 2
		c.MaxRequestBytes = 1
		c.Auth = func(*http.Request) error {
			if attempts.Add(1) == 1 {
				close(started)
				<-release

				return errors.New("synthetic secret")
			}

			return nil
		}
	})

	done := make(chan *httptest.ResponseRecorder, 1)

	go func() { done <- exchange(g, "alice", "POST", "", "a") }()

	<-started
	// An oversized upload would yield 413 if admission happened after buffering.
	blocked := exchange(g, "bob", "POST", "", "ab")

	close(release)

	failed := <-done
	if blocked.Code != 503 || failed.Code != 502 || attempts.Load() != 1 {
		t.Fatalf("blocked=%d failed=%d attempts=%d", blocked.Code, failed.Code, attempts.Load())
	}

	if w := exchange(g, "bob", "POST", "", "ab"); w.Code != 413 || attempts.Load() != 1 {
		t.Fatal("failed authentication retained the session reservation or oversized upload was authenticated")
	}

	if w := exchange(g, "bob", "POST", "", "b"); w.Code != 200 || w.Header().Get(sessionHeader) == "" {
		t.Fatal("failed upload retained the session reservation")
	}
}

func TestRejectedResponsesReleaseCapacityWithoutMapping(t *testing.T) {
	var calls atomic.Int32

	g := gateway(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(sessionHeader, "native")
		w.Header().Set("WWW-Authenticate", "synthetic challenge")

		switch calls.Add(1) {
		case 1:
			w.WriteHeader(http.StatusUnauthorized)
		case 2:
			w.WriteHeader(http.StatusTemporaryRedirect)
		case 3:
			w.Header().Add(sessionHeader, "second")
		case 4:
			w.Header().Set("X-Reject", "yes")
		}
	}, func(c *Config) {
		c.MaxSessions = 1
		c.MaxConcurrentRequests = 1
		c.ObserveResponse = func(r *http.Response) error {
			if r.Header.Get("WWW-Authenticate") != "synthetic challenge" {
				t.Error("challenge unavailable to observer")
			}

			if r.Header.Get("X-Reject") != "" {
				return errors.New("synthetic observer failure")
			}

			return nil
		}
	})
	for i := range 4 {
		w := exchange(g, "alice", "POST", "", "")
		if w.Code != 502 || w.Header().Get(sessionHeader) != "" || w.Header().Get("WWW-Authenticate") != "" || strings.Contains(w.Body.String(), "synthetic") {
			t.Fatalf("response %d leaked metadata or retained capacity: %d", i, w.Code)
		}
	}

	w := exchange(g, "alice", "POST", "", "")
	if w.Code != 200 || w.Header().Get(sessionHeader) == "" || calls.Load() != 5 {
		t.Fatal("rejected response retained capacity or triggered replay")
	}
}
