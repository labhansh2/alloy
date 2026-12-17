package node

import (
	"context"
	"errors"
	"net/http"
	"time"

	upstream "alloy/internal/http"
	"alloy/internal/nodesession"

	"alloy/internal/wire"
	"alloy/service"
)

// HTTP resolves an authorized native HTTP connection without running a node
// session. Every subsequent gateway request checks grants and revocation again.
func (n *Node) HTTP(ctx context.Context, name string) (service.Connection, error) {
	if err := nodesession.ValidateName(name); err != nil || name == "." || name == ".." {
		return service.Connection{}, errors.New("invalid HTTP service name")
	}

	if n.token == "" {
		return service.Connection{}, errors.New("HTTP access requires an Alloy client token")
	}

	r, err := http.NewRequestWithContext(ctx, http.MethodGet, n.serverURL+wire.HTTPAccessPath(name), nil)
	if err != nil {
		return service.Connection{}, errors.New("create HTTP access request")
	}

	r.Header.Set("Authorization", "Bearer "+n.token)

	response, err := upstream.Client(5 * time.Second).Do(r)
	if err != nil {
		return service.Connection{}, errors.New("HTTP access request failed")
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusNoContent {
		return service.Connection{}, errors.New("HTTP access rejected")
	}

	return service.NewConnection(n.serverURL+wire.HTTPGatewayPath(name)+"/", n.token), nil
}
