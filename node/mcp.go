package node

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	mcpwire "alloy/internal/mcp/wire"
	"alloy/internal/nodesession"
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

	if public {
		r.URL.RawQuery = "public=true"
	}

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

	endpoint := n.serverURL + mcpwire.GatewayPath(name)
	if public {
		endpoint = response.Header.Get(mcpwire.EndpointHeader)

		u, err := url.Parse(endpoint)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
			return mcp.Connection{}, errors.New("server did not return a valid public HTTPS MCP endpoint")
		}
	}

	return mcp.NewConnection(endpoint, n.token), nil
}
