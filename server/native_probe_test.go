package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"alloy/mcp"
	"alloy/server"
)

func TestMCPNativeConcurrentProbes(t *testing.T) {
	for _, tc := range []struct {
		name         string
		first        int
		second       int
		logout       bool
		reinitialize bool
		wantFirst    int
		wantSecond   int
		mode         string
	}{
		{name: "equivalent public proofs", first: 200, second: 200, wantFirst: 200, wantSecond: 200, mode: "not_required"},
		{name: "challenge beats public proof", first: 401, second: 200, wantFirst: 502, wantSecond: 502, mode: "setup_required"},
		{name: "public proof beats stale challenge", first: 200, second: 401, wantFirst: 200, wantSecond: 502, mode: "not_required"},
		{name: "logout invalidates probes for absent record", first: 200, second: 401, logout: true, wantFirst: 502, wantSecond: 502, mode: "unknown"},
		{name: "logout then new public proof", first: 200, second: 200, logout: true, reinitialize: true, wantFirst: 502, wantSecond: 502, mode: "not_required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			arrived := make(chan int, 2)
			release := [2]chan struct{}{make(chan struct{}), make(chan struct{})}

			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct{ ID int }

				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.ID < 1 || request.ID > 3 {
					t.Errorf("unexpected initialization ID %d: %v", request.ID, err)
					http.Error(w, "invalid request", http.StatusBadRequest)

					return
				}

				status := http.StatusOK

				if request.ID < 3 {
					arrived <- request.ID

					select {
					case <-release[request.ID-1]:
					case <-r.Context().Done():
						return
					}

					status = [2]int{tc.first, tc.second}[request.ID-1]
				}

				if status == http.StatusUnauthorized {
					w.Header().Set("WWW-Authenticate", "Bearer")
					w.WriteHeader(status)

					return
				}

				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "id: prime\ndata:\n\ndata: %s\n\n", publicProbeResult(request.ID))
			}))
			defer remote.Close()

			srv, conn := nativeProbeConnection(t, remote.URL, 0)

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			first, second := make(chan error, 1), make(chan error, 1)

			go func() { first <- sendNativeProbe(ctx, conn, 1, tc.wantFirst) }()
			go func() { second <- sendNativeProbe(ctx, conn, 2, tc.wantSecond) }()

			for range 2 {
				select {
				case <-arrived:
				case <-ctx.Done():
					t.Fatal("both probes did not reach the upstream")
				}
			}

			if tc.logout {
				if _, err := srv.LogoutAuth(ctx, "mcp/native"); err != nil {
					t.Fatal(err)
				}
			}

			if tc.reinitialize {
				if err := sendNativeProbe(ctx, conn, 3, http.StatusOK); err != nil {
					t.Fatal(err)
				}
			}

			close(release[0])

			if err := <-first; err != nil {
				t.Fatal("first probe:", err)
			}

			close(release[1])

			if err := <-second; err != nil {
				t.Fatal("second probe:", err)
			}

			if state, err := srv.AuthStatus(ctx, "mcp/native"); err != nil || state.State != tc.mode {
				t.Fatalf("stored mode = %q, want %q: %v", state.State, tc.mode, err)
			}
		})
	}
}

func TestMCPNativeProbeStopsWithExchange(t *testing.T) {
	for _, cause := range []string{"caller cancellation", "gateway deadline"} {
		t.Run(cause, func(t *testing.T) {
			primed, upstreamDone := make(chan struct{}), make(chan struct{})

			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(upstreamDone)

				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "id: prime\r\ndata:\r\n\r\n")
				_ = http.NewResponseController(w).Flush()

				close(primed)
				<-r.Context().Done()
			}))
			defer remote.Close()

			var exchangeTimeout time.Duration
			if cause == "gateway deadline" {
				exchangeTimeout = 500 * time.Millisecond
			}

			srv, conn := nativeProbeConnection(t, remote.URL, exchangeTimeout)

			ctx, timeout := context.WithTimeout(t.Context(), 5*time.Second)
			defer timeout()

			probe, cancel := context.WithCancel(ctx)
			defer cancel()

			outcome := make(chan error, 1)
			start := time.Now()

			go func() { outcome <- sendNativeProbe(probe, conn, 1, http.StatusBadGateway) }()

			select {
			case <-primed:
			case <-ctx.Done():
				t.Fatal("probe did not reach the upstream")
			}

			if cause == "caller cancellation" {
				cancel()

				if err := <-outcome; !errors.Is(err, context.Canceled) {
					t.Fatal("probe did not return caller cancellation:", err)
				}
			} else if err := <-outcome; err != nil {
				// At the exchange deadline the downstream write is also expired.
				// Net/http may close the stream before the gateway can write a 502.
				var networkErr *probeTransportError
				if !errors.As(err, &networkErr) || ctx.Err() != nil {
					t.Fatal("probe did not terminate at the exchange deadline:", err)
				}
			}

			select {
			case <-upstreamDone:
			case <-ctx.Done():
				t.Fatal("upstream stayed open after the exchange ended")
			}

			if cause == "gateway deadline" && time.Since(start) < exchangeTimeout {
				t.Fatal("probe returned before the configured exchange deadline")
			}

			if state, err := srv.AuthStatus(ctx, "mcp/native"); err != nil || state.State != "unknown" {
				t.Fatal("incomplete SSE proof changed mode:", state, err)
			}
		})
	}
}

type probeTransportError struct{ err error }

func (e *probeTransportError) Error() string { return e.err.Error() }
func (e *probeTransportError) Unwrap() error { return e.err }

func nativeProbeConnection(t *testing.T, endpoint string, timeout time.Duration) (*server.Server, mcp.Connection) {
	t.Helper()

	srv := server.New(server.WithCredentialStore("mcp/native", &authMemoryStore{}))
	if err := srv.AddMCP("native", mcp.Config{URL: endpoint, Auth: mcp.NativeAuthorization{}, Timeout: timeout}); err != nil {
		t.Fatal(err)
	}

	const token = "alloy-native-probe-test-credential"
	if err := srv.AddClient("native-client", server.Client{Token: token, MCP: []string{"native"}}); err != nil {
		t.Fatal(err)
	}

	n := httpNode(t, runHTTPServer(t, srv), token)

	conn, err := n.MCP(t.Context(), "native")
	if err != nil {
		t.Fatal(err)
	}

	return srv, conn
}

func sendNativeProbe(ctx context.Context, conn mcp.Connection, id, wantStatus int) error {
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"initialize"}`, id)

	r, err := http.NewRequestWithContext(ctx, "POST", conn.URL(), strings.NewReader(body))
	if err != nil {
		return err
	}

	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")

	response, err := conn.HTTPClient().Do(r)
	if err != nil {
		return &probeTransportError{err}
	}
	defer response.Body.Close()

	data, err := io.ReadAll(response.Body)
	if err != nil {
		return &probeTransportError{err}
	}

	if response.StatusCode != wantStatus || response.Header.Get("WWW-Authenticate") != "" {
		return fmt.Errorf("status = %d, want %d, challenge = %q", response.StatusCode, wantStatus, response.Header.Get("WWW-Authenticate"))
	}

	if wantStatus == http.StatusOK {
		want := "id: prime\ndata:\n\ndata: " + publicProbeResult(id) + "\n\n"
		if string(data) != want {
			return fmt.Errorf("response bytes changed: %q", data)
		}
	}

	return nil
}

func publicProbeResult(id int) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":{"protocolVersion":"2025-11-25","capabilities":{},"serverInfo":{"name":"public","version":"1"}}}`, id)
}
