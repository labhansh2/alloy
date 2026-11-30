package ngrok_test

import (
	"context"
	"errors"
	"testing"

	"alloy/tunnel"
	"alloy/tunnel/ngrok"
)

var _ tunnel.Opener = ngrok.Open

func TestConfigurationMappingAndCancellation(t *testing.T) {
	if session, err := (ngrok.Config{StartupTimeout: -1}).Open(context.Background(), "http://127.0.0.1:12345"); err == nil || session != nil {
		t.Fatal("timeout validation was lost at the adapter")
	}

	if session, err := (ngrok.Config{Executable: t.TempDir() + "/not-installed"}).Open(context.Background(), "http://127.0.0.1:12345"); err == nil || session != nil {
		t.Fatal("executable selection was lost at the adapter")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := ngrok.Open(ctx, "http://127.0.0.1:12345"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled opener: %v", err)
	}
}
