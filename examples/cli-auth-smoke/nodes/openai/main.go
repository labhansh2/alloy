package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"alloy/node"
	"alloy/provider/openai"

	native "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	model := flag.String("model", os.Getenv("OPENAI_MODEL"), "OpenAI model available to this account")

	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	n, err := node.New(node.Config{Name: "cli-auth-openai", ServerName: "cli-auth-smoke"})
	if err != nil {
		return err
	}

	connection, err := n.Provider(ctx, "openai-oauth")
	if err != nil {
		return err
	}

	client := openai.Client(connection)

	var catalog struct {
		Models []struct {
			Slug       string `json:"slug"`
			Visibility string `json:"visibility"`
		} `json:"models"`
	}

	if err := client.Get(ctx, "models", nil, &catalog); err != nil {
		return fmt.Errorf("OpenAI model catalog failed: %w", err)
	}

	selected := ""

	for _, entry := range catalog.Models {
		if entry.Visibility == "list" && entry.Slug != "" && (*model == "" || entry.Slug == *model) {
			selected = entry.Slug
			break
		}
	}

	if selected == "" {
		return errors.New("no matching model in the ChatGPT plan catalog")
	}

	stream := client.Responses.NewStreaming(ctx, responses.ResponseNewParams{
		Model: selected,
		Input: responses.ResponseNewParamsInputUnion{OfInputItemList: responses.ResponseInputParam{
			responses.ResponseInputItemParamOfMessage("Reply with a short greeting.", responses.EasyInputMessageRoleUser),
		}},
		Store: native.Bool(false),
	})
	defer stream.Close()

	gotText := false
	completed := false

	for stream.Next() {
		event := stream.Current()
		if event.Type == "response.output_text.delta" {
			fmt.Print(event.Delta)

			gotText = true
		}

		if event.Type == "response.completed" {
			completed = true
		}
	}

	if err := stream.Err(); err != nil {
		return fmt.Errorf("OpenAI request failed: %w", err)
	}

	if !completed {
		return errors.New("OpenAI stream ended without response.completed")
	}

	if !gotText {
		return errors.New("OpenAI response contained no text")
	}

	fmt.Println()

	return nil
}
