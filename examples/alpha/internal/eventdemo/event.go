// Package eventdemo defines the event contract shared by the alpha nodes.
package eventdemo

import (
	"context"
	"encoding/json"
	"fmt"

	"alloy/node"
)

const Subject = "alpha.message.v1"

type Message struct {
	Text string `json:"text"`
}

// PrintMessage decodes and prints a delivered demo message.
func PrintMessage(_ context.Context, event node.Event) error {
	var message Message
	if err := json.Unmarshal(event.Payload, &message); err != nil {
		return fmt.Errorf("decode event message: %w", err)
	}

	_, err := fmt.Printf("Received %s from %s: %q\n", event.ID, event.Producer, message.Text)

	return err
}
