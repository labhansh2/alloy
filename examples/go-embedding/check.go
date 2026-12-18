package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"alloy/node"
	"alloy/provider/openai"

	native "github.com/modelcontextprotocol/go-sdk/mcp"
	openaisdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
)

func checkGateways(ctx context.Context, n *node.Node) error {
	report, err := readReport(ctx, n)
	if err != nil {
		return err
	}

	provider, err := n.Provider(ctx, "summarizer")
	if err != nil {
		return err
	}

	client := openai.Client(provider)

	summary, err := client.Responses.New(ctx, responses.ResponseNewParams{
		Model: "briefing-demo",
		Input: responses.ResponseNewParamsInputUnion{OfString: openaisdk.String("Summarize the morning report.")},
	}, option.WithMaxRetries(0))
	if err != nil {
		// Vendor errors can include request details; keep this example's logs narrow.
		return errors.New("native Responses call failed")
	}

	note, err := readNote(ctx, n)
	if err != nil {
		return err
	}

	fmt.Printf("http: %s\nprovider: %s\nmcp: %s\n", report, summary.OutputText(), note)

	return nil
}

func readReport(ctx context.Context, n *node.Node) (string, error) {
	connection, err := n.HTTP(ctx, "reports")
	if err != nil {
		return "", err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, connection.BaseURL()+"daily", nil)
	if err != nil {
		return "", err
	}

	response, err := connection.HTTPClient().Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("read report: HTTP %d", response.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, 4096))

	return string(body), err
}

func readNote(ctx context.Context, n *node.Node) (string, error) {
	connection, err := n.MCP(ctx, "notes")
	if err != nil {
		return "", err
	}

	client := native.NewClient(&native.Implementation{Name: "briefing-check", Version: "1"}, nil)

	session, err := client.Connect(ctx, &native.StreamableClientTransport{
		Endpoint: connection.URL(), HTTPClient: connection.HTTPClient(),
	}, nil)
	if err != nil {
		return "", err
	}
	defer session.Close()

	if session.ID() == "" {
		return "", errors.New("expected a stateful MCP session")
	}

	result, err := session.CallTool(ctx, &native.CallToolParams{Name: "note"})
	if err != nil {
		return "", err
	}

	if result.IsError || len(result.Content) != 1 {
		return "", errors.New("unexpected MCP tool result")
	}

	text, ok := result.Content[0].(*native.TextContent)
	if !ok {
		return "", errors.New("expected MCP text content")
	}

	return text.Text, nil
}
