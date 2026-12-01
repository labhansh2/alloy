package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"

	"alloy/examples/alpha/internal/eventdemo"
	"alloy/examples/alpha/internal/eventsetup"
	"alloy/node"
	"alloy/server"
)

func runLocalEvents(ctx context.Context, srv *server.Server) error {
	if os.Getenv("ALLOY_EVENT_STORE_PATH") == "" {
		dir, err := os.MkdirTemp("", "alloy-local-events-")
		if err != nil {
			return err
		}

		defer os.RemoveAll(dir)

		if err := srv.SetEventStorePath(filepath.Join(dir, "events.sqlite")); err != nil {
			return err
		}
	}

	// Keep the normal per-subject grants, with distinct process-local tokens
	// that the operator doesn't have to distribute.
	publisherToken := localToken()
	subscriberToken := localToken()

	if err := eventsetup.AddMessageClients(srv, publisherToken, subscriberToken); err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	nodesDone := make(chan error, 1)

	go func() {
		select {
		case <-ctx.Done():
			nodesDone <- nil
		case <-srv.Ready():
			err := runLocalNodes(ctx, "http://"+srv.Addr(), publisherToken, subscriberToken)
			if err != nil && ctx.Err() == nil {
				nodesDone <- err

				cancel()

				return
			}

			nodesDone <- nil
		}
	}()

	serverErr := srv.Run(ctx)

	cancel()

	if err := <-nodesDone; err != nil {
		return err
	}

	return serverErr
}

func localToken() string {
	token := make([]byte, 32)
	_, _ = rand.Read(token)

	return hex.EncodeToString(token)
}

func runLocalNodes(ctx context.Context, url, publisherToken, subscriberToken string) error {
	publisher, err := node.New(node.Config{
		Name: "event-publisher-node", ServerURL: url, ClientToken: publisherToken,
	})
	if err != nil {
		return err
	}

	subscriber, err := node.New(node.Config{
		Name: "event-subscriber-node", ServerURL: url, ClientToken: subscriberToken,
	})
	if err != nil {
		return err
	}

	sub, err := subscriber.Subscribe(ctx, "inbox", eventdemo.Subject)
	if err != nil {
		return err
	}

	id, err := publisher.Publish(ctx, eventdemo.Subject, eventdemo.Message{Text: "hello from the server process"})
	if err != nil {
		return err
	}

	log.Printf("Local publisher accepted %s on %s", id, eventdemo.Subject)

	return sub.Run(ctx, eventdemo.PrintMessage)
}
