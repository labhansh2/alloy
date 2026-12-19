package node

import (
	"context"
	"errors"
	"net/http"

	"alloy/internal/nodesession"
	"alloy/internal/wire"

	"alloy/service"
)

// HTTP resolves an authorized native HTTP connection without running a node
// session. Every subsequent gateway request checks grants and revocation again.
func (n *Node) HTTP(ctx context.Context, name string) (service.Connection, error) {
	if !nodesession.ValidResourceName(name) {
		return service.Connection{}, errors.New("invalid HTTP service name")
	}

	response, err := n.access(ctx, accessRequest{
		resource: "HTTP",
		path:     wire.HTTPAccessPath(name),
		success:  http.StatusNoContent,
	})
	if err != nil {
		return service.Connection{}, err
	}
	defer response.Body.Close()

	return service.NewConnection(n.serverURL+wire.HTTPGatewayPath(name)+"/", n.token), nil
}
