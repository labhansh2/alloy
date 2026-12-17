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

	if *model == "" {
		return errors.New("set OPENAI_MODEL or pass -model")
	}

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

	stream := client.Responses.NewStreaming(ctx, responses.ResponseNewParams{
		Model: *model,
		Input: responses.ResponseNewParamsInputUnion{OfInputItemList: responses.ResponseInputParam{
			responses.ResponseInputItemParamOfMessage("Reply with a short greeting.", responses.EasyInputMessageRoleUser),
		}},
		Store: native.Bool(false),
	})
	defer stream.Close()

	gotText := false

	for stream.Next() {
		event := stream.Current()
		if event.Type == "response.output_text.delta" {
			fmt.Print(event.Delta)

			gotText = true
		}
	}

	if err := stream.Err(); err != nil {
		return fmt.Errorf("OpenAI request failed: %w", err)
	}

	if !gotText {
		return errors.New("OpenAI response contained no text")
	}

	fmt.Println()

	return nil
}
