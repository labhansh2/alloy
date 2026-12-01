// Command codex-relay-node uses the native Codex SDK to discuss Notion with OpenCode.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"alloy/examples/alpha/internal/codexrun"
	"alloy/examples/alpha/internal/harnessrelay"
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
	start := flag.Bool("start", false, "start the conversation about General Notes")

	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	n, err := node.New(node.Config{
		Name: "codex-relay-node", ServerURL: *serverURL, ClientToken: os.Getenv("ALLOY_CLIENT_TOKEN"),
	})
	if err != nil {
		return err
	}

	profile, err := n.HarnessProfile(ctx, harnessrelay.CodexProfile)
	if err != nil {
		return err
	}

	turn := func(ctx context.Context, prompt string) (string, error) {
		turnCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()

		return codexrun.Run(turnCtx, "../mcp-call-codex-node/run.mjs", profile, prompt, os.Stderr)
	}

	return harnessrelay.Run(ctx, n, harnessrelay.OpenCodeMessage, harnessrelay.CodexMessage, *start, turn)
}
