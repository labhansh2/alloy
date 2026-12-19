package node

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"alloy/internal/nodesession"
	"alloy/internal/wire"

	"alloy/mcp"
)

// MCP independently checks the client's connection-wide grant and returns
// native endpoint settings. Run is not required. This neither initializes an
// MCP session nor probes upstream readiness. Every HTTP exchange rechecks access.
func (n *Node) MCP(ctx context.Context, name string) (mcp.Connection, error) {
	return n.mcpConnection(ctx, name, false)
}

// PublicMCP checks the client's MCP grant and discovers the server's published
// HTTPS endpoint. The server must have a ready tunnel. Token is the existing
// Alloy client credential, with all its grants, not a narrowed delegated token.
// Like MCP, this does not require Run or open an MCP session.
func (n *Node) PublicMCP(ctx context.Context, name string) (mcp.Connection, error) {
	return n.mcpConnection(ctx, name, true)
}

func (n *Node) mcpConnection(ctx context.Context, name string, public bool) (mcp.Connection, error) {
	if !nodesession.ValidResourceName(name) {
		return mcp.Connection{}, errors.New("invalid MCP name")
	}

	request := accessRequest{
		resource: "MCP",
		path:     wire.MCPAccessPath(name),
		success:  http.StatusNoContent,
	}
	if public {
		request.query = url.Values{"public": {"true"}}
	}

	response, err := n.access(ctx, request)
	if err != nil {
		return mcp.Connection{}, err
	}
	defer response.Body.Close()

	endpoint := n.serverURL + wire.MCPGatewayPath(name)
	if public {
		endpoint = response.Header.Get(wire.MCPEndpointHeader)

		u, err := url.Parse(endpoint)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return mcp.Connection{}, errors.New("server did not return a valid public HTTPS MCP endpoint")
		}
	}

	return mcp.NewConnection(endpoint, n.token), nil
}
