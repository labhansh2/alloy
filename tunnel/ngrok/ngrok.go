// Package ngrok publishes a loopback HTTP origin using the installed ngrok CLI.
// Configure ngrok separately, or supply NGROK_AUTHTOKEN in the server environment.
// Credentials are never passed as command-line arguments or printed by Alloy.
package ngrok

import (
	"context"
	"time"

	engine "alloy/internal/tunnel/ngrok"
	"alloy/tunnel"
)

// Config controls process startup, not gateway permissions. Zero values use
// ngrok from PATH and a 30-second startup deadline. No installation or login is
// performed automatically. Ngrok's existing agent configuration still applies.
type Config struct {
	Executable     string
	StartupTimeout time.Duration
}

// Open starts the default CLI integration. Construction/configuration remains
// side-effect free until Open is called by the running server.
func Open(ctx context.Context, target string) (tunnel.Session, error) {
	return (Config{}).Open(ctx, target)
}

func (c Config) Open(ctx context.Context, target string) (tunnel.Session, error) {
	session, err := engine.Open(ctx, target, engine.Config{
		Executable: c.Executable, StartupTimeout: c.StartupTimeout,
	})
	if err != nil {
		return nil, err
	}

	return session, nil
}
