// Command mcp-call-codex-node gets Alloy settings and lets Codex handle Notion MCP.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"alloy/node"

	"github.com/joho/godotenv"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		return err
	}

	serverURL := flag.String("server", os.Getenv("ALLOY_SERVER_URL"), "local Alloy server URL")

	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	n, err := node.New(node.Config{
		Name: "mcp-call-codex-node", ServerURL: *serverURL,
		ClientToken: os.Getenv("ALLOY_CLIENT_TOKEN"),
	})
	if err != nil {
		return err
	}

	connection, err := n.Provider(ctx, "openai")
	if err != nil {
		return err
	}

	notion, err := n.MCP(ctx, "notion")
	if err != nil {
		return err
	}

	settings, err := json.Marshal(map[string]string{
		"providerURL": connection.BaseURL(), "providerToken": connection.Token(),
		"mcpURL": notion.URL(), "mcpToken": notion.Token(),
	})
	if err != nil {
		return err
	}

	// Settings go over stdin, not command arguments or user-managed MCP env vars.
	cmd := exec.CommandContext(ctx, "node", "run.mjs")
	cmd.Stdin = bytes.NewReader(settings)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 5 * time.Second

	return cmd.Run()
}
