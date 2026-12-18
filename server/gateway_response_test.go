package server_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"alloy/internal/wire"
	"alloy/mcp"
	"alloy/provider/custom"
	"alloy/server"
	"alloy/service"
)

func TestGatewayResponseMetadata(t *testing.T) {
	const payload = `{"jsonrpc":"2.0","id":1,"result":{}}`

	for _, protocol := range []string{"http", "provider", "mcp"} {
		t.Run(protocol, func(t *testing.T) {
			for _, tc := range []struct {
				name       string
				upstream   http.HandlerFunc
				wantStatus int
				wantBody   string
				trailers   bool
				upload     bool
			}{
				{
					name: "early hints and final metadata",
					upstream: func(w http.ResponseWriter, _ *http.Request) {
						h := w.Header()
						h.Set("Link", "</private>; rel=preload")
						h.Set("Mcp-Session-Id", "synthetic-upstream-session")
						h.Set("Set-Cookie", "synthetic=early")
						w.WriteHeader(http.StatusEarlyHints)
						clear(h)

						h.Set("Content-Type", "application/json")
						h.Set("Set-Cookie", "synthetic=final")
						h.Set("Set-Cookie2", "synthetic=legacy")
						h.Set("WWW-Authenticate", `Bearer realm="synthetic"`)
						h.Set("Proxy-Authenticate", `Basic realm="synthetic"`)
						_, _ = io.WriteString(w, payload)
					},
					wantStatus: http.StatusOK,
					wantBody:   payload,
				},
				{
					name: "early hints and transport failure",
					upstream: func(w http.ResponseWriter, _ *http.Request) {
						w.Header().Set("Set-Cookie", "synthetic=early")
						w.WriteHeader(http.StatusEarlyHints)
						panic(http.ErrAbortHandler)
					},
					wantStatus: http.StatusBadGateway,
				},
				{
					name: "declared and late trailers",
					upstream: func(w http.ResponseWriter, _ *http.Request) {
						h := w.Header()
						h.Set("Connection", "x-hop, X-Other-Hop")
						h.Set("Trailer", "X-Declared, Set-Cookie, X-Hop")
						_, _ = io.WriteString(w, payload)
						w.(http.Flusher).Flush()
						h.Set("X-Declared", "declared")
						h.Set("Set-Cookie", "synthetic=declared")
						h.Set("X-Hop", "synthetic=hop")
						h.Set(http.TrailerPrefix+"X-Late", "late")
						h.Set(http.TrailerPrefix+"X-Other-Hop", "synthetic=late-hop")
						h.Set(http.TrailerPrefix+"Set-Cookie2", "synthetic=late-cookie")
						h.Set(http.TrailerPrefix+"WWW-Authenticate", `Bearer realm="synthetic"`)
						h.Set(http.TrailerPrefix+"Proxy-Authenticate", `Basic realm="synthetic"`)
						h.Set(http.TrailerPrefix+"Upgrade", "synthetic")
					},
					wantStatus: http.StatusOK,
					wantBody:   payload,
					trailers:   true,
				},
				{
					name: "switching protocols",
					upstream: func(w http.ResponseWriter, _ *http.Request) {
						w.Header().Set("Connection", "Upgrade")
						w.Header().Set("Upgrade", "synthetic")
						w.Header().Set("Set-Cookie", "synthetic=upgrade")
						w.WriteHeader(http.StatusSwitchingProtocols)
					},
					wantStatus: http.StatusBadGateway,
				},
				{
					name: "redirect",
					upstream: func(w http.ResponseWriter, r *http.Request) {
						w.Header().Set("Link", "</private>; rel=preload")
						w.WriteHeader(http.StatusEarlyHints)
						w.Header().Del("Link")
						http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
					},
					wantStatus: http.StatusBadGateway,
				},
				{
					name: "expect continue upload",
					upstream: func(w http.ResponseWriter, r *http.Request) {
						w.Header().Set("Set-Cookie", "synthetic=continue")
						w.WriteHeader(http.StatusContinue)
						w.Header().Del("Set-Cookie")

						if _, err := io.Copy(w, r.Body); err != nil {
							t.Error(err)
						}
					},
					wantStatus: http.StatusOK,
					wantBody:   payload,
					upload:     true,
				},
			} {
				t.Run(tc.name, func(t *testing.T) {
					client, endpoint, token := responseGateway(t, protocol, tc.upstream)

					ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
					defer cancel()

					method := http.MethodGet

					var upload io.Reader
					if tc.upload {
						method = http.MethodPost
						upload = strings.NewReader(payload)
					}

					var informational []int

					ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
						Got1xxResponse: func(code int, header textproto.MIMEHeader) error {
							if len(header) != 0 {
								t.Errorf("unexpected informational metadata: %v", header)
							}

							informational = append(informational, code)

							return nil
						},
					})

					req, err := http.NewRequestWithContext(ctx, method, endpoint, upload)
					if err != nil {
						t.Fatal(err)
					}

					req.Header.Set("Authorization", "Bearer "+token)

					if tc.upload {
						req.Header.Set("Expect", "100-continue")
					}

					res, err := client.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					defer res.Body.Close()

					wantTrailers := tc.trailers && protocol != "mcp"
					if wantTrailers {
						if _, ok := res.Trailer["X-Declared"]; !ok || len(res.Trailer) != 1 {
							t.Errorf("unexpected trailer declarations: %v", res.Trailer)
						}
					} else if len(res.Trailer) != 0 {
						t.Errorf("unexpected trailer declarations: %v", res.Trailer)
					}

					body, err := io.ReadAll(res.Body)
					if err != nil {
						t.Fatal(err)
					}

					if res.StatusCode != tc.wantStatus {
						t.Errorf("status = %d, want %d", res.StatusCode, tc.wantStatus)
					}

					if tc.wantBody != "" && string(body) != tc.wantBody {
						t.Errorf("body = %q, want %q", body, tc.wantBody)
					}

					if tc.upload {
						if len(informational) != 1 || informational[0] != http.StatusContinue {
							t.Errorf("informational statuses = %v, want only the downstream 100", informational)
						}
					} else if len(informational) != 0 {
						t.Errorf("unexpected informational statuses: %v", informational)
					}

					for _, key := range []string{"Set-Cookie", "Set-Cookie2", "WWW-Authenticate", "Proxy-Authenticate", "Upgrade", "Location", "Link", "Mcp-Session-Id"} {
						if res.Header.Values(key) != nil {
							t.Errorf("unexpected response header %s: %v", key, res.Header.Values(key))
						}
					}

					if wantTrailers {
						if len(res.Trailer) != 2 || res.Trailer.Get("X-Declared") != "declared" || res.Trailer.Get("X-Late") != "late" {
							t.Errorf("unexpected trailers: %v", res.Trailer)
						}
					} else if len(res.Trailer) != 0 {
						t.Errorf("unexpected trailers: %v", res.Trailer)
					}
				})
			}
		})
	}
}

func TestGatewayResponseStreaming(t *testing.T) {
	for _, protocol := range []string{"http", "provider", "mcp"} {
		t.Run(protocol, func(t *testing.T) {
			const firstEvent = "data: first\n\n"

			cancelled := make(chan struct{})

			client, endpoint, token := responseGateway(t, protocol, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, firstEvent)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				close(cancelled)
			})

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
			if err != nil {
				t.Fatal(err)
			}

			req.Header.Set("Authorization", "Bearer "+token)

			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()

			buf := make([]byte, len(firstEvent))
			if _, err := io.ReadFull(res.Body, buf); err != nil || string(buf) != firstEvent || res.Header.Get("Content-Type") != "text/event-stream" {
				t.Fatalf("first SSE event = %q, content type = %q, error = %v", buf, res.Header.Get("Content-Type"), err)
			}

			cancel()

			select {
			case <-cancelled:
			case <-time.After(5 * time.Second):
				t.Fatal("stream cancellation did not reach upstream")
			}
		})
	}
}

func responseGateway(t *testing.T, protocol string, handler http.HandlerFunc) (*http.Client, string, string) {
	t.Helper()

	const name = "native"

	token := strings.Repeat("r", 32)
	remote := httptest.NewServer(handler)
	t.Cleanup(remote.Close)

	srv := server.New()
	config := service.HTTP{BaseURL: remote.URL, Auth: service.NoAuth{}}

	grants := server.Client{Token: token}

	var path string

	var err error

	switch protocol {
	case "http":
		err = srv.AddHTTP(name, config)
		grants.HTTP = []string{name}
		path = wire.HTTPGatewayPath(name) + "/request"
	case "provider":
		err = srv.AddProvider(name, custom.Provider(config))
		grants.Providers = []string{name}
		path = wire.ProviderGatewayPath(name) + "/request"
	case "mcp":
		err = srv.AddMCP(name, mcp.Config{URL: remote.URL, Auth: service.NoAuth{}})
		grants.MCP = []string{name}
		path = wire.MCPGatewayPath(name)
	default:
		t.Fatalf("unknown gateway protocol %q", protocol)
	}

	if err != nil {
		t.Fatal(err)
	}

	if err := srv.AddClient("native-client", grants); err != nil {
		t.Fatal(err)
	}

	transport := &http.Transport{ExpectContinueTimeout: 10 * time.Second}
	t.Cleanup(transport.CloseIdleConnections)

	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	return client, runHTTPServer(t, srv) + path, token
}
