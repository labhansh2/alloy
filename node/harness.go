package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"alloy/harness"
	"alloy/internal/harness/wire"
	mcpwire "alloy/internal/mcp/wire"
	providerwire "alloy/internal/provider/wire"
	"alloy/mcp"
	"alloy/provider"
)

// HarnessProfile resolves a profile and its local native connection settings.
// The server checks the profile grant and every referenced connection grant.
// Run is not required; no native SDK, harness process, or session is started.
func (n *Node) HarnessProfile(ctx context.Context, name string) (harness.Connection, error) {
	if !wire.ValidName(name) {
		return harness.Connection{}, errors.New("invalid harness profile name")
	}

	if n.token == "" {
		return harness.Connection{}, errors.New("harness profile access requires an Alloy client token")
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, n.serverURL+wire.Prefix+name, nil)
	if err != nil {
		return harness.Connection{}, errors.New("cannot create harness profile request")
	}

	request.Header.Set("Authorization", "Bearer "+n.token)

	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport, Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return harness.Connection{}, ctx.Err()
		}

		return harness.Connection{}, errors.New("harness profile request failed")
	}

	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return harness.Connection{}, fmt.Errorf("harness profile access rejected (HTTP %d)", response.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, wire.MaxProfileBytes+1))
	if err != nil || len(body) > wire.MaxProfileBytes {
		return harness.Connection{}, errors.New("invalid harness profile response")
	}

	var profile harness.Profile
	if err := json.Unmarshal(body, &profile); err != nil || profile.Validate() != nil {
		return harness.Connection{}, errors.New("invalid harness profile response")
	}

	connection := harness.Connection{
		Profile:  profile,
		Provider: provider.NewConnection(n.serverURL+providerwire.GatewayPath(profile.Provider)+"/", n.token),
		MCP:      make(map[string]mcp.Connection, len(profile.MCP)),
	}

	for _, name := range profile.MCP {
		connection.MCP[name] = mcp.NewConnection(n.serverURL+mcpwire.GatewayPath(name), n.token)
	}

	return connection, nil
}
