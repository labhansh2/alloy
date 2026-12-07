// OpenAI smoke test: make one native Responses API call through Alloy.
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

	"github.com/joho/godotenv"
	native "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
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

	prompt := flag.String("prompt", "Reply with a short greeting.", "text to send to OpenAI")

	flag.Parse()

	model := os.Getenv("OPENAI_MODEL")
	if model == "" {
		return errors.New("set OPENAI_MODEL")
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	config := node.Config{
		Name: "openai-smoke-test", ServerURL: os.Getenv("ALLOY_SERVER_URL"),
		ClientToken: os.Getenv("ALLOY_OPENAI_TOKEN"),
	}
	if name := os.Getenv("ALLOY_SERVER_NAME"); name != "" {
		config.ServerName, config.ServerURL, config.ClientToken = name, "", ""
	}

	n, err := node.New(config)
	if err != nil {
		return err
	}

	connection, err := n.Provider(ctx, "openai")
	if err != nil {
		return err
	}

	client := openai.Client(connection)

	stream := client.Responses.NewStreaming(ctx, responses.ResponseNewParams{
		Model: model,
		Input: responses.ResponseNewParamsInputUnion{OfInputItemList: responses.ResponseInputParam{
			responses.ResponseInputItemParamOfMessage(*prompt, responses.EasyInputMessageRoleUser),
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
