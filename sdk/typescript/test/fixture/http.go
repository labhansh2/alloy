package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"alloy/internal/wire"
	"alloy/node"
	"alloy/server"
	"alloy/service"
)

// Registration stays in the Go fixture. Only the observations both clients
// assert are shared in sdk/protocol/http.json.
type httpRecord struct {
	ID, Title string
	Available bool
}

type httpScenario struct {
	Request      struct{ Method, Path, Query, Body string }
	Record       httpRecord
	Status       struct{ OK, NotModified, Unauthorized, Forbidden, UpstreamRedirect int }
	BlockedPaths []string
}

type httpFixture struct {
	scenario       httpScenario
	hits           atomic.Int32
	streamCanceled atomic.Int32
}

func loadHTTPFixture() (*httpFixture, error) {
	b, err := os.ReadFile("sdk/protocol/http.json")
	if err != nil {
		return nil, err
	}

	f := new(httpFixture)
	if err := json.Unmarshal(b, &f.scenario); err != nil {
		return nil, err
	}

	return f, nil
}

func (f *httpFixture) handler(redirectURL string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)

		store, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		bearer, key := r.Header.Get("Authorization"), r.Header.Get("X-Api-Key")

		switch store {
		case "primary":
			if bearer != "Bearer fixture-upstream-only" || key != "" {
				http.Error(w, "expected upstream bearer", 500)
				return
			}
		case "archive":
			if key != "fixture-archive-only" || bearer != "" {
				http.Error(w, "expected upstream API key header", 500)
				return
			}
		default:
			http.NotFound(w, r)
			return
		}

		if r.Header.Get("Cookie") != "" || r.Header.Get("Cookie2") != "" || r.Header.Get("Proxy-Authorization") != "" {
			http.Error(w, "caller credentials reached upstream", 500)
			return
		}

		switch path {
		case "redirect":
			http.Redirect(w, r, redirectURL, http.StatusTemporaryRedirect)
		case "cached":
			w.Header().Set("ETag", `"fixture"`)
			w.WriteHeader(http.StatusNotModified)
		case "stream":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: first\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			f.streamCanceled.Add(1)
		default:
			expect := f.scenario.Request

			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
			if err != nil || path != expect.Path || r.Method != expect.Method ||
				r.URL.RawQuery != expect.Query || string(body) != expect.Body ||
				r.Header.Get("Content-Type") != "application/json" {
				http.Error(w, "native request changed", 400)
				return
			}

			w.Header().Set("Set-Cookie", "upstream=private")
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"id":"42","title":"synthetic inventory","available":true}`)
		}
	})
}

// Run the public Go client against the same services used by the TypeScript
// worker. This check does not join the worker's event inbox.
func (f *httpFixture) checkGo(ctx context.Context, s *server.Server, baseURL string, names []string, tokens map[string]string, collector, redirect string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	newNode := func(baseURL, client string) (*node.Node, error) {
		return node.New(node.Config{Name: "go-http", ServerURL: baseURL, ClientToken: tokens[client]})
	}

	worker, err := newNode(baseURL, "worker")
	if err != nil {
		return err
	}

	var connections []service.Connection

	for _, name := range names {
		connection, err := worker.HTTP(ctx, name)
		if err != nil {
			return err
		}

		if connection.BaseURL() != baseURL+wire.HTTPGatewayPath(name)+"/" {
			return errors.New("unexpected Go HTTP gateway base")
		}

		connections = append(connections, connection)
	}

	if f.hits.Load() != 0 {
		return errors.New("unexpected upstream request during Go HTTP resolution")
	}

	check := f.scenario

	for _, connection := range connections {
		if err := checkGoRecord(ctx, connection, check); err != nil {
			return err
		}
	}

	client := connections[0].HTTPClient()
	base := connections[0].BaseURL()

	for _, tc := range []struct {
		path   string
		status int
	}{
		{"cached", check.Status.NotModified},
		{"redirect", check.Status.UpstreamRedirect},
	} {
		if err := checkGoStatus(ctx, client, base+tc.path, "", tc.status); err != nil {
			return err
		}
	}

	before := f.hits.Load()
	blocked := []string{collector, connections[1].BaseURL()}

	for _, path := range check.BlockedPaths {
		blocked = append(blocked, base+path)
	}

	for _, target := range blocked {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return err
		}

		if response, err := client.Do(req); err == nil {
			_ = response.Body.Close()
			return errors.New("out-of-scope destination accepted by Go HTTP client")
		}
	}

	if err := checkGoStatus(ctx, client, base, "http://browser.invalid", check.Status.Forbidden); err != nil {
		return err
	}

	for _, tc := range []struct {
		endpoint, client, name string
		status                 int
	}{
		{baseURL, "provider-only", names[0], check.Status.Forbidden},
		{baseURL, "worker", "unregistered", check.Status.Forbidden},
		{baseURL, "invalid", names[0], check.Status.Unauthorized},
		{baseURL, "go-revoked", names[0], check.Status.Unauthorized},
		{redirect, "worker", names[0], http.StatusTemporaryRedirect},
	} {
		peer, err := newNode(tc.endpoint, tc.client)
		if err != nil {
			return err
		}

		if tc.client == "provider-only" {
			if _, err := peer.Provider(ctx, tc.name); err != nil {
				return err
			}
		}

		if tc.client == "go-revoked" {
			cached, err := peer.HTTP(ctx, tc.name)
			if err != nil {
				return err
			}

			s.RevokeClient(tc.client)

			if err := checkGoStatus(ctx, cached.HTTPClient(), cached.BaseURL(), "", tc.status); err != nil {
				return err
			}
		}

		_, err = peer.HTTP(ctx, tc.name)

		var access *node.AccessError
		if !errors.As(err, &access) || access.StatusCode != tc.status {
			return fmt.Errorf("unexpected Go HTTP access result for %s at %s: expected %d, got %v", tc.client, tc.name, tc.status, err)
		}
	}

	if f.hits.Load() != before {
		return errors.New("blocked Go HTTP request contacted upstream")
	}

	aborted, stop := context.WithCancel(ctx)
	stop()

	if _, err := worker.HTTP(aborted, names[0]); !errors.Is(err, context.Canceled) {
		return errors.New("cancellation ignored during Go HTTP resolution")
	}

	return nil
}

func checkGoRecord(ctx context.Context, connection service.Connection, check httpScenario) error {
	request := check.Request

	req, err := http.NewRequestWithContext(ctx, request.Method, connection.BaseURL()+request.Path+"?"+request.Query, strings.NewReader(request.Body))
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "caller")
	req.Header.Set("X-Api-Key", "caller")
	req.Header.Set("Cookie", "caller")
	req.Header.Set("Cookie2", "caller")
	req.Header.Set("Proxy-Authorization", "caller")

	response, err := connection.HTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	var record httpRecord

	if response.StatusCode != check.Status.OK || response.Header.Get("Set-Cookie") != "" ||
		json.NewDecoder(response.Body).Decode(&record) != nil || record != check.Record {
		return fmt.Errorf("unexpected Go HTTP record or metadata (status %d)", response.StatusCode)
	}

	return nil
}

func checkGoStatus(ctx context.Context, client *http.Client, target, origin string, status int) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}

	if origin != "" {
		req.Header.Set("Origin", origin)
	}

	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode != status {
		return fmt.Errorf("unexpected Go native HTTP status for %s: got %d, want %d", req.URL.Path, response.StatusCode, status)
	}

	return nil
}
