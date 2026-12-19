package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"alloy/internal/nodesession"
	"alloy/internal/wire"

	"alloy/harness"

	"alloy/mcp"
	"alloy/provider"
)

// HarnessProfile resolves a profile and its local native connection settings.
// The server checks the profile grant and every referenced connection grant.
// Run is not required; no native SDK, harness process, or session is started.
func (n *Node) HarnessProfile(ctx context.Context, name string) (harness.Connection, error) {
	if !nodesession.ValidResourceName(name) {
		return harness.Connection{}, errors.New("invalid harness profile name")
	}

	response, err := n.access(ctx, accessRequest{
		resource: "harness profile",
		path:     wire.HarnessProfilePrefix + name,
		success:  http.StatusOK,
	})
	if err != nil {
		return harness.Connection{}, err
	}
	defer response.Body.Close()

	body, err := io.ReadAll(io.LimitReader(response.Body, wire.MaxProfileBytes+1))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return harness.Connection{}, fmt.Errorf("harness profile access request failed: %w", ctxErr)
		}

		return harness.Connection{}, errors.New("invalid harness profile response")
	}

	if len(body) > wire.MaxProfileBytes {
		return harness.Connection{}, errors.New("invalid harness profile response")
	}

	var profile harness.Profile
	if err := json.Unmarshal(body, &profile); err != nil || profile.Validate() != nil {
		return harness.Connection{}, errors.New("invalid harness profile response")
	}

	connection := harness.Connection{
		Profile:  profile,
		Provider: provider.NewConnection(n.serverURL+wire.ProviderGatewayPath(profile.Provider)+"/", n.token),
		MCP:      make(map[string]mcp.Connection, len(profile.MCP)),
	}

	for _, name := range profile.MCP {
		connection.MCP[name] = mcp.NewConnection(n.serverURL+wire.MCPGatewayPath(name), n.token)
	}

	return connection, nil
}
