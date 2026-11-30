// Package tunnel defines the lifecycle of an explicitly published HTTPS tunnel.
// It does not issue credentials, grant access, or change the forwarded protocol.
package tunnel

import "context"

// Opener starts a tunnel forwarding to a server-owned HTTP loopback origin.
// It must honor ctx during startup and for the lifetime of the tunnel. Callers
// must Close a successful session. Failure must not leave a tunnel running.
type Opener func(ctx context.Context, target string) (Session, error)

// Session is a running tunnel. Implementations must support concurrent Wait and
// Close calls. Close stops the tunnel, unblocks Wait, and joins owned processes.
type Session interface {
	// URL is the published HTTPS origin, with no path, credentials, query, or fragment.
	URL() string
	// Wait blocks until the tunnel stops. Unexpected exits should return an error.
	Wait() error
	// Close is idempotent. Cancellation and an intentional close are normal stops.
	Close() error
}
