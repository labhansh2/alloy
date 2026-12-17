package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"alloy/node"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	n, err := node.New(node.Config{Name: "cli-auth-github", ServerName: "cli-auth-smoke"})
	if err != nil {
		return err
	}

	connection, err := n.HTTP(ctx, "github")
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, connection.BaseURL()+"user", nil)
	if err != nil {
		return err
	}

	req.Header.Set("Accept", "application/vnd.github+json")

	response, err := connection.HTTPClient().Do(req)
	if err != nil {
		return fmt.Errorf("GitHub request failed: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub returned HTTP %d", response.StatusCode)
	}

	var user struct {
		Login string `json:"login"`
	}
	if err := json.NewDecoder(response.Body).Decode(&user); err != nil {
		return err
	}

	if user.Login == "" {
		return errors.New("GitHub response omitted the authenticated login")
	}

	fmt.Printf("GitHub authenticated as %s\n", user.Login)

	return nil
}
