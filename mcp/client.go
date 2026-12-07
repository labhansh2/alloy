package mcp

import (
	"context"

	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Connect opens a native MCP session using an authorized Alloy connection.
// The caller owns its lifetime and must close it. Native protocol negotiation
// is retained; no tool-call wrapper or Alloy-maintained catalog is introduced.
// For custom native client capabilities/options, use Connection settings directly.
func Connect(ctx context.Context, connection Connection) (*native.ClientSession, error) {
	client := native.NewClient(&native.Implementation{Name: "alloy", Version: "1"}, nil)

	return client.Connect(ctx, &native.StreamableClientTransport{
		Endpoint: connection.URL(), HTTPClient: connection.HTTPClient(),
		DisableStandaloneSSE: true, MaxRetries: -1,
	}, nil)
}
