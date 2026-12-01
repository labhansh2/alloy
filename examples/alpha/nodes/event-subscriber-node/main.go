// Command event-subscriber-node handles deliveries from a durable subscription.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"alloy/examples/alpha/internal/eventdemo"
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

	n, err := node.New(node.Config{
		Name: "event-subscriber-node", ServerURL: *serverURL, ClientToken: os.Getenv("ALLOY_CLIENT_TOKEN"),
	})
	if err != nil {
		return err
	}

	const subscription = "inbox"

	sub, err := n.Subscribe(ctx, subscription, eventdemo.Subject)
	if err != nil {
		return err
	}

	fmt.Printf("Listening on %s (subscription %s)\n", eventdemo.Subject, subscription)

	return sub.Run(ctx, eventdemo.PrintMessage)
}
