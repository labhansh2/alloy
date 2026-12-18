package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"alloy/internal/wire"
	"alloy/mcp"
	"alloy/service"
)

func TestInboxDomains(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.sqlite")

	var srv *Server

	start := func(scoped, local string) func() {
		t.Helper()

		srv = New()
		if err := srv.SetEventStorePath(path); err != nil {
			t.Fatal(err)
		}

		if err := srv.EnableLocalAccess(local); err != nil {
			t.Fatal(err)
		}

		if err := srv.AddClient("worker", Client{Token: scoped, Events: EventGrants{Subscribe: []string{"jobs"}, Publish: []string{"jobs"}}}); err != nil {
			t.Fatal(err)
		}

		return runEventServer(t, srv)
	}
	post := func(token, label, path, body string, want int) wire.LeasedEvent {
		t.Helper()

		req, err := http.NewRequestWithContext(t.Context(), "POST", "http://"+srv.Addr()+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}

		req.Header.Set("Authorization", "Bearer "+token)

		if label != "" {
			req.Header.Set("X-Alloy-Node", label)
		}

		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()

		if res.StatusCode != want {
			t.Fatalf("%s: got %d want %d", path, res.StatusCode, want)
		}

		var work wire.LeasedEvent
		if want == 200 {
			if err := json.NewDecoder(res.Body).Decode(&work); err != nil {
				t.Fatal(err)
			}

			if work.Event.Producer != "worker" || work.Lease == "" {
				t.Fatalf("bad delivery: %+v", work)
			}
		}

		return work
	}

	const (
		sub     = `{"name":"inbox","subject":"jobs"}`
		publish = `{"subject":"jobs","payload":1}`
	)

	stop := start(dreamerToken, watcherToken)
	post(dreamerToken, "spoof", wire.SubscribePath, sub, 204)
	post(dreamerToken, "", wire.PublishPath, publish, 201)
	post(watcherToken, "worker", wire.ClaimPath, sub, 404)
	post(watcherToken, "worker", wire.SubscribePath, sub, 204)
	post(watcherToken, "worker", wire.PublishPath, publish, 201)
	post(watcherToken, "other", wire.ClaimPath, sub, 404)
	post(watcherToken, "", wire.ClaimPath, sub, 404)
	stop()

	const rotatedLocal = "rotated-local-1234567890abcdefghijk"
	start(observerToken, rotatedLocal)
	post(dreamerToken, "worker", wire.ClaimPath, sub, 401)
	post(watcherToken, "worker", wire.ClaimPath, sub, 401)
	scoped := post(observerToken, "instance1", wire.ClaimPath, sub, 200)

	local := post(rotatedLocal, "worker", wire.ClaimPath, sub, 200)
	if scoped.Event.ID == local.Event.ID {
		t.Fatal("local inbox inherited earlier scoped delivery")
	}

	finish := func(work wire.LeasedEvent) string {
		data, err := json.Marshal(wire.FinishRequest{Subscription: wire.Subscription{Name: "inbox", Subject: "jobs"}, Lease: work.Lease, Outcome: wire.Ack})
		if err != nil {
			t.Fatal(err)
		}

		return string(data)
	}
	post(observerToken, "worker", wire.FinishPath, finish(local), 409)
	post(rotatedLocal, "worker", wire.FinishPath, finish(scoped), 409)
	post(observerToken, "instance2", wire.FinishPath, finish(scoped), 204)
	post(rotatedLocal, "worker", wire.FinishPath, finish(local), 204)
	srv.RevokeClient("worker")
	post(observerToken, "worker", wire.ClaimPath, sub, 401)
}

func TestSessionDomains(t *testing.T) {
	var calls atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Mcp-Session-Id", "upstream")
		w.WriteHeader(200)
	}))
	defer upstream.Close()

	srv := New()
	if err := srv.AddMCP("notes", mcp.Config{URL: upstream.URL, Auth: service.NoAuth{}}); err != nil {
		t.Fatal(err)
	}

	if err := srv.EnableLocalAccess(watcherToken); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddClient("worker", Client{Token: dreamerToken, MCP: []string{"notes"}}); err != nil {
		t.Fatal(err)
	}

	call := func(token, label, method, id string, want int) string {
		t.Helper()

		r := httptest.NewRequest(method, wire.MCPGatewayPath("notes"), nil)
		r.SetPathValue("mcp", "notes")
		r.Header.Set("Authorization", "Bearer "+token)

		if label != "" {
			r.Header.Set("X-Alloy-Node", label)
		}

		if id != "" {
			r.Header.Set("Mcp-Session-Id", id)
		}

		w := httptest.NewRecorder()
		srv.mcpHandler(w, r)

		if w.Code != want {
			t.Fatalf("%s got %d: %s want %d", method, w.Code, w.Body.String(), want)
		}

		return w.Header().Get("Mcp-Session-Id")
	}
	scoped := call(dreamerToken, "", "POST", "", 200)

	local := call(watcherToken, "worker", "POST", "", 200)
	if scoped == "" || local == "" || scoped == local {
		t.Fatal("missing or duplicate session")
	}

	for _, method := range []string{"GET", "POST", "DELETE"} {
		call(watcherToken, "worker", method, scoped, 404)
		call(dreamerToken, "worker", method, local, 404)
	}

	if calls.Load() != 2 {
		t.Fatal("other owner reached upstream")
	}

	call(watcherToken, "", "GET", local, 200)
	call(watcherToken, "other", "DELETE", local, 200)
	call(watcherToken, "worker", "GET", local, 404)
	call(dreamerToken, "spoof", "POST", scoped, 200)
	call(dreamerToken, "", "DELETE", scoped, 200)
	call(dreamerToken, "", "GET", scoped, 404)
	id := call(dreamerToken, "", "POST", "", 200)

	srv.RevokeClient("worker")
	call(dreamerToken, "", "GET", id, 401)
}
