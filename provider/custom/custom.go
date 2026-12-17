// Package custom registers caller-configured native inference upstreams using
// the same HTTP declaration, gateway, authentication lifecycle, and grants.
package custom

import (
	"alloy/provider"
	"alloy/service"
)

// Provider selects provider grants for a common HTTP declaration. The name is
// supplied separately to server.AddProvider. Registration validates the config.
func Provider(config service.HTTP) provider.Config {
	return provider.Config{HTTP: config}
}
