package node

import (
	"context"
	"errors"
	"net/http"

	"alloy/internal/nodesession"
	"alloy/internal/wire"

	"alloy/provider"
)

// Provider checks access and returns settings for the provider's native HTTP
// client or SDK. This is an independent authenticated request, not a message on
// the node session; it may be used by an application without calling Run.
// The connection retains this client's grants, not a new per-provider token.
// Every gateway request rechecks access, expiry, and revocation on the server.
func (n *Node) Provider(ctx context.Context, name string) (provider.Connection, error) {
	if !nodesession.ValidResourceName(name) {
		return provider.Connection{}, errors.New("invalid provider name")
	}

	response, err := n.access(ctx, accessRequest{
		resource: "provider",
		path:     wire.ProviderAccessPath(name),
		success:  http.StatusNoContent,
	})
	if err != nil {
		return provider.Connection{}, err
	}
	defer response.Body.Close()

	return provider.NewConnection(n.serverURL+wire.ProviderGatewayPath(name)+"/", n.token), nil
}
