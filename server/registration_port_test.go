package server_test

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"alloy/mcp"
	"alloy/provider"
	"alloy/server"
	"alloy/service"
)

func TestRegistrationRejectsInvalidOutboundPortsBeforeUpstreamIO(t *testing.T) {
	var calls atomic.Int64

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	for _, endpoint := range []string{
		"https://example.com:",
		"https://[::1]:",
		"https://example.com:0",
		"https://example.com:65536",
		"https://example.com:99999",
		"https://example.com:http",
		"http://127.0.0.1:0",
	} {
		t.Run(endpoint, func(t *testing.T) {
			if err := server.New().AddHTTP("api", service.HTTP{BaseURL: endpoint, Auth: service.NoAuth{}}); err == nil {
				t.Fatal("HTTP registration accepted invalid port")
			}

			if err := server.New().AddProvider("api", provider.Config{HTTP: service.HTTP{BaseURL: endpoint, Auth: service.NoAuth{}}}); err == nil {
				t.Fatal("provider registration accepted invalid port")
			}

			if err := server.New().AddMCP("api", mcp.Config{URL: endpoint, Auth: service.NoAuth{}}); err == nil {
				t.Fatal("MCP registration accepted invalid port")
			}
		})
	}

	for _, endpoint := range []string{
		"https://example.com",
		"https://example.com:1",
		"https://example.com:443",
		"https://example.com:65535",
		"https://[::1]:8443",
		upstream.URL,
		upstream.URL + "/v1",
	} {
		if err := server.New().AddHTTP("api", service.HTTP{BaseURL: endpoint, Auth: service.NoAuth{}}); err != nil {
			t.Fatalf("HTTP registration rejected valid port in %s: %v", endpoint, err)
		}

		if err := server.New().AddProvider("api", provider.Config{HTTP: service.HTTP{BaseURL: endpoint, Auth: service.NoAuth{}}}); err != nil {
			t.Fatalf("provider registration rejected valid port in %s: %v", endpoint, err)
		}

		if err := server.New().AddMCP("api", mcp.Config{URL: endpoint, Auth: service.NoAuth{}}); err != nil {
			t.Fatalf("MCP registration rejected valid port in %s: %v", endpoint, err)
		}
	}

	if calls.Load() != 0 {
		t.Fatalf("registration made %d upstream requests", calls.Load())
	}
}
