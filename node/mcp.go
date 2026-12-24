package node

import (
	"context"
	"errors"
	"net/http"

	"alloy/internal/nodesession"
	"alloy/internal/wire"

	"alloy/mcp"
)

// MCP independently checks the client's connection-wide grant and returns
// native endpoint settings. Run is not required. This neither initializes an
// MCP session nor probes upstream readiness. Every HTTP exchange rechecks access.
func (n *Node) MCP(ctx context.Context, name string) (mcp.Connection, error) {
	if !nodesession.ValidResourceName(name) {
		return mcp.Connection{}, errors.New("invalid MCP name")
	}

	request := accessRequest{
		resource: "MCP",
		path:     wire.MCPAccessPath(name),
		success:  http.StatusNoContent,
	}

	response, err := n.access(ctx, request)
	if err != nil {
		return mcp.Connection{}, err
	}
	defer response.Body.Close()

	endpoint := n.serverURL + wire.MCPGatewayPath(name)

	return mcp.NewConnection(endpoint, n.token), nil
}
