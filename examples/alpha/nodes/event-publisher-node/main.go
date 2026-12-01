// Command event-publisher-node publishes one durable event and exits.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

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
	message := flag.String("message", "hello from the publisher", "text to publish")

	flag.Parse()

	n, err := node.New(node.Config{
		Name: "event-publisher-node", ServerURL: *serverURL, ClientToken: os.Getenv("ALLOY_CLIENT_TOKEN"),
	})
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	id, err := n.Publish(ctx, eventdemo.Subject, eventdemo.Message{Text: *message})
	if err != nil {
		return err
	}

	fmt.Printf("Published %s on %s\n", id, eventdemo.Subject)

	return nil
}
