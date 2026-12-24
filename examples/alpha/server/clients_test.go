package main

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"alloy/node"
	"alloy/server"
)

func TestHostedGrants(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "AppData", "ALLOY_HOME"} {
		t.Setenv(key, home)
	}

	t.Setenv("ALLOY_CLIENT_TOKEN", strings.Repeat("a", 48))
	t.Setenv("ALLOY_MCP_CALL_TOKEN", "")

	provider := strings.Repeat("b", 48)
	hosted := strings.Repeat("c", 48)

	t.Setenv("ALLOY_MCP_API_TOKEN", provider)
	t.Setenv("ALLOY_HOSTED_MCP_TOKEN", hosted)
	t.Setenv("OPENAI_API_KEY", "fixture")

	s := server.New(server.WithName("test"))
	if err := addConnections(s, "fixture"); err != nil {
		t.Fatal(err)
	}

	if err := addClients(s, true); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	done := make(chan error, 1)

	go func() { done <- s.Run(ctx) }()

	select {
	case <-s.Ready():
	case err := <-done:
		t.Fatalf("startup: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	defer func() {
		cancel()

		if err := <-done; err != nil {
			t.Error(err)
		}
	}()

	for _, token := range []string{provider, hosted} {
		n, err := node.New(node.Config{Name: "test", ServerURL: "http://" + s.Addr(), ClientToken: token})
		if err != nil {
			t.Fatal(err)
		}

		_, providerErr := n.Provider(ctx, "openai-api")
		_, mcpErr := n.MCP(ctx, "notion")

		allowed, denied := providerErr, mcpErr
		if token == hosted {
			allowed, denied = mcpErr, providerErr
		}

		var access *node.AccessError
		if allowed != nil || !errors.As(denied, &access) || access.StatusCode != http.StatusForbidden {
			t.Fatalf("allowed: %v, denied: %v", allowed, denied)
		}
	}
}
