// Run a local briefing workflow using only the Go SDK.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"alloy/harness/opencode"
	"alloy/node"
)

const (
	serverName = "briefing"
	subject    = "briefing.requested"
	inbox      = "requests"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: briefing upstream ADDRESS | status/setup/serve UPSTREAM_URL | check | profile | subscribe | publish MESSAGE | receive")
	}

	switch args[0] {
	case "upstream":
		if len(args) != 2 {
			return errors.New("upstream needs a loopback address, such as 127.0.0.1:8097")
		}

		return runUpstream(ctx, args[1])
	case "status", "setup", "serve":
		if len(args) != 2 {
			return errors.New("status, setup and serve need the upstream URL")
		}

		return host(ctx, args[0], args[1])
	default:
		return runNode(ctx, args)
	}
}

func runNode(ctx context.Context, args []string) error {
	command := args[0]
	if command == "publish" && len(args) != 2 || command != "publish" && len(args) != 1 {
		return errors.New("only publish takes a message argument")
	}

	// Subscribe and receive use the same label so they own the same inbox.
	label := "briefing-" + command
	if command == "subscribe" || command == "receive" {
		label = "briefing-worker"
	}

	n, err := node.New(node.Config{ServerName: serverName, Name: label})
	if err != nil {
		return err
	}

	switch command {
	case "check":
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()

		return checkGateways(ctx, n)
	case "profile":
		connection, err := n.HarnessProfile(ctx, "briefing")
		if err != nil {
			return err
		}

		config, err := opencode.Config(connection)
		if err != nil {
			return err
		}

		fmt.Println(string(config))
	case "publish":
		id, err := n.Publish(ctx, subject, args[1])
		if err != nil {
			return err
		}

		fmt.Println(id)
	case "subscribe", "receive":
		sub, err := n.Subscribe(ctx, inbox, subject)
		if err != nil {
			return err
		}

		if command == "subscribe" {
			fmt.Println("inbox created")

			return nil
		}

		return sub.Run(ctx, func(_ context.Context, event node.Event) error {
			_, err := fmt.Printf("received %s from %s: %s\n", event.ID, event.Producer, event.Payload)

			return err
		})
	default:
		return fmt.Errorf("unknown command %q", command)
	}

	return nil
}
