package main

import (
	"context"
	"strings"
	"testing"

	"alloy/server"
)

func TestRealServiceDeclarations(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("LOCAL_MCP_URL", "http://127.0.0.1:3001/mcp")
	t.Setenv("ALLOY_OPENAI_TOKEN", strings.Repeat("o", 32))
	t.Setenv("ALLOY_INBOX_TOKEN", strings.Repeat("i", 32))
	t.Setenv("ALLOY_BRIEF_TOKEN", strings.Repeat("b", 32))

	srv := server.New(server.WithName("native-connections-test"))
	if err := register(srv); err != nil {
		t.Fatal(err)
	}

	if err := registerClients(srv); err != nil {
		t.Fatal(err)
	}
	// Dispose registrations without starting a listener, keyring access, or login.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := srv.Run(ctx); err != nil {
		t.Fatal(err)
	}
}
