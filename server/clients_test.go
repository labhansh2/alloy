package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"alloy/harness"
	"alloy/internal/wire"
	"alloy/mcp"
	"alloy/provider"
	"alloy/service"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func TestRequestAuthorization(t *testing.T) {
	var calls atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	root := localTestHome(t)
	srv := New(WithName("requests"), WithAccess(SameUser()))
	api := service.HTTP{BaseURL: upstream.URL, Auth: service.NoAuth{}}
	names := []string{"shared"}
	must := func(err error) {
		t.Helper()

		if err != nil {
			t.Fatal(err)
		}
	}
	must(srv.SetEventStorePath(filepath.Join(t.TempDir(), "events.sqlite")))
	must(srv.AddHTTP("shared", api))
	must(srv.AddProvider("shared", provider.Config{HTTP: api}))
	must(srv.AddMCP("shared", mcp.Config{URL: upstream.URL, Auth: service.NoAuth{}}))
	must(srv.AddHarnessProfile("shared", harness.Profile{Provider: "shared", MCP: names, Codex: &harness.CodexOptions{}}))

	register := func(name string, c Client) string {
		t.Helper()

		c.Token = rand.Text() + rand.Text()
		must(srv.AddClient(name, c))

		return c.Token
	}
	full := Client{HTTP: names, Providers: names, MCP: names, HarnessProfiles: names, Events: EventGrants{Publish: names, Subscribe: names}}
	scoped := register("worker", full)
	expired := register("expired", full)
	revoked := register("revoked", full)
	empty := register("empty", Client{})
	publisher := register("publisher", Client{HTTP: names, MCP: names, HarnessProfiles: names, Events: EventGrants{Publish: names}})
	subscriber := register("subscriber", Client{Providers: names, HarnessProfiles: names, Events: EventGrants{Subscribe: names}})
	noProfile := register("no-profile", Client{Providers: names, MCP: names})

	for digest, p := range srv.clients {
		if p.name == "expired" {
			p.expiresAt = time.Now().Add(-time.Second)
			srv.clients[digest] = p
		}
	}

	runEventServer(t, srv)
	local := publishedBinding(t, root, srv, "requests").Token

	if !srv.RevokeClient("revoked") {
		t.Fatal("missing client")
	}

	base := "http://" + srv.Addr()
	headers := func(token string) http.Header {
		h := make(http.Header)
		h.Set("X-Alloy-Node", "spoof")

		if token != "" {
			h.Set("Authorization", "Bearer "+token)
		}

		return h
	}
	check := func(token, path, body string, want int) []byte {
		t.Helper()

		method := http.MethodGet
		if body != "" {
			method = http.MethodPost
		}

		req, err := http.NewRequestWithContext(t.Context(), method, base+path, strings.NewReader(body))
		must(err)

		req.Header = headers(token)
		res, err := http.DefaultClient.Do(req)
		must(err)

		defer res.Body.Close()

		data, err := io.ReadAll(res.Body)
		must(err)

		if res.StatusCode != want {
			t.Fatalf("%s: got %d (%s), want %d", path, res.StatusCode, data, want)
		}

		return data
	}
	handshake := func(token, want string) {
		t.Helper()

		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()

		conn, res, err := websocket.Dial(ctx, base+wire.NodeSessionPath, &websocket.DialOptions{HTTPHeader: headers(token)})
		if want == "denied" {
			if err == nil || res == nil || res.StatusCode != 401 {
				t.Fatalf("expected unauthorized handshake: %v", err)
			}

			return
		}

		must(err)

		defer conn.CloseNow()

		must(wsjson.Write(ctx, conn, wire.NodeSessionMessage{Type: "hello", Version: wire.NodeSessionVersion, Name: "other"}))

		var reply wire.NodeSessionMessage
		must(wsjson.Read(ctx, conn, &reply))

		if reply.Type != "welcome" || reply.Client != want {
			t.Fatalf("unexpected welcome: %+v", reply)
		}
	}

	const (
		sub     = `{"name":"inbox","subject":"shared"}`
		publish = `{"subject":"shared","payload":1}`
		finish  = `{"name":"inbox","subject":"shared","lease":"missing","outcome":"ack"}`
	)

	profile := wire.HarnessProfilePrefix + "shared"
	routes := []struct {
		path, body string
		status     int
	}{
		{wire.HTTPAccessPath("shared"), "", 204},
		{wire.HTTPGatewayPath("shared") + "/test", "", 200},
		{wire.ProviderAccessPath("shared"), "", 204},
		{wire.ProviderGatewayPath("shared") + "/test", "", 200},
		{wire.MCPAccessPath("shared"), "", 204},
		{wire.MCPGatewayPath("shared"), "message", 200},
		{profile, "", 200},
		{wire.SubscribePath, sub, 204},
		{wire.PublishPath, publish, 201},
		{wire.ClaimPath, sub, 200},
		{wire.FinishPath, finish, 204},
	}

	for _, token := range []string{"", "wrong", expired, revoked, empty} {
		status := 401

		identity := "denied"
		if token == "" {
			identity = ""
		}

		if token == empty {
			status = 403
			identity = "empty"
		}

		handshake(token, identity)

		for _, route := range routes {
			check(token, route.path, route.body, status)
		}
	}

	check(publisher, wire.ProviderGatewayPath("shared")+"/test", "", 403)
	check(subscriber, wire.HTTPGatewayPath("shared")+"/test", "", 403)
	check(subscriber, wire.PublishPath, publish, 403)
	check(publisher, wire.SubscribePath, sub, 403)
	check(publisher, wire.ClaimPath, sub, 403)
	check(publisher, wire.FinishPath, finish, 403)

	for _, token := range []string{publisher, subscriber, noProfile} {
		check(token, profile, "", 403)
	}

	if calls.Load() != 0 {
		t.Fatal("denied request reached upstream")
	}

	for token, identity := range map[string]string{local: "spoof", scoped: "worker"} {
		handshake(token, identity)

		var work wire.LeasedEvent

		for _, route := range routes {
			body := route.body
			if route.path == wire.FinishPath {
				body = strings.Replace(body, "missing", work.Lease, 1)
			}

			data := check(token, route.path, body, route.status)
			if route.path == wire.ClaimPath {
				must(json.Unmarshal(data, &work))

				if work.Event.Producer != identity || work.Lease == "" {
					t.Fatalf("unexpected delivery: %+v", work)
				}
			}
		}
	}

	if calls.Load() != 6 {
		t.Fatalf("got %d upstream calls", calls.Load())
	}
}

func TestClaimPollDeadline(t *testing.T) {
	limit := time.Now().Add(wire.PollDuration)

	early := limit.Add(-time.Second)
	for _, tc := range []struct{ expiry, want time.Time }{
		{time.Time{}, limit},
		{limit.Add(time.Second), limit},
		{early, early},
	} {
		client := principal{expiresAt: tc.expiry}
		if got := client.pollDeadline(limit); got != tc.want {
			t.Errorf("expiry %v: got %v, want %v", tc.expiry, got, tc.want)
		}
	}
}
