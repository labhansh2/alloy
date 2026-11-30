package node

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	mcpwire "alloy/internal/mcp/wire"
	"alloy/internal/nodesession"
	"alloy/mcp"
)

// MCP independently checks the client's connection-wide grant and returns
// native endpoint settings. Run is not required. This neither initializes an
// MCP session nor probes upstream readiness. Every HTTP exchange rechecks access.
func (n *Node) MCP(ctx context.Context, name string) (mcp.Connection, error) {
	if err := nodesession.ValidateName(name); err != nil || name == "." || name == ".." {
		return mcp.Connection{}, errors.New("invalid MCP name")
	}

	if n.token == "" {
		return mcp.Connection{}, errors.New("MCP access requires an Alloy client token")
	}

	r, err := http.NewRequestWithContext(ctx, http.MethodGet, n.serverURL+mcpwire.AccessPath(name), nil)
	if err != nil {
		return mcp.Connection{}, errors.New("create MCP access request")
	}

	r.Header.Set("Authorization", "Bearer "+n.token)

	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport, Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("Alloy MCP redirects are not supported") },
	}

	response, err := client.Do(r)
	if err != nil {
		return mcp.Connection{}, errors.New("MCP access request failed")
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusNoContent {
		return mcp.Connection{}, fmt.Errorf("MCP access rejected (HTTP %d)", response.StatusCode)
	}

	return mcp.NewConnection(n.serverURL+mcpwire.GatewayPath(name), n.token), nil
}
