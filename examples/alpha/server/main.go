// Command server composes the alpha Alloy examples.
package main

import (
	"alloy/service"
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"alloy/examples/alpha/internal/eventsetup"
	"alloy/server"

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

	listen := flag.String("listen", "127.0.0.1:0", "HTTP listen IP and port")
	login := flag.Bool("login", false, "set up Notion and OpenAI authentication, then exit")

	localEvents := flag.Bool("local-events", false, "run only the co-located event demo")

	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := server.New(server.WithName("alpha"), server.WithListenAddr(*listen))

	if path := os.Getenv("ALLOY_EVENT_STORE_PATH"); path != "" {
		if err := srv.SetEventStorePath(path); err != nil {
			return err
		}
	}

	if *localEvents {
		if *login {
			return errors.New("-local-events cannot be combined with -login")
		}

		return runLocalEvents(ctx, srv)
	}

	apiKey := os.Getenv("OPENAI_API_KEY")
	if err := addConnections(srv, apiKey); err != nil {
		return err
	}

	if *login {
		return srv.LoginAuth(ctx, service.LoginOptions{})
	}

	if err := addClients(srv, apiKey != ""); err != nil {
		return err
	}

	if err := eventsetup.AddMessageClients(srv, os.Getenv("ALLOY_EVENT_PUBLISHER_TOKEN"), os.Getenv("ALLOY_EVENT_SUBSCRIBER_TOKEN")); err != nil {
		return err
	}

	codexToken := os.Getenv("ALLOY_CODEX_RELAY_TOKEN")
	openCodeToken := os.Getenv("ALLOY_OPENCODE_RELAY_TOKEN")

	relayLog, err := eventsetup.AddRelay(srv, codexToken, openCodeToken, os.Getenv("ALLOY_HARNESS_EVENT_LOG"))
	if err != nil {
		return err
	}

	if relayLog != nil {
		defer relayLog.Close()

		log.Printf("Harness relay event log: %s", relayLog.Name())
	}

	return srv.Run(ctx)
}
