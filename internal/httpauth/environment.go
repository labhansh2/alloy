package httpauth

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
)

// EnvironmentKey resolves a server-owned API key lazily. The first nonempty
// variable wins; invalid values fail closed without falling back. It neither
// assembles SDK registrations nor persists credentials or starts login flows.
type EnvironmentKey struct {
	header string
	names  []string
}

// NewEnvironmentKey owns a copy of the variable names and performs no I/O.
// Authenticate and Check are safe to call concurrently.
func NewEnvironmentKey(header string, variables ...string) *EnvironmentKey {
	return &EnvironmentKey{header: header, names: append([]string(nil), variables...)}
}

func (k *EnvironmentKey) resolve() (func(*http.Request) error, error) {
	for _, name := range k.names {
		if key := os.Getenv(name); key != "" {
			auth, err := APIKey(k.header, key)
			if err != nil {
				return nil, errors.New("invalid API key in " + name)
			}

			return auth, nil
		}
	}

	return nil, errors.New("API key required; set " + strings.Join(k.names, " or ") + " on the server")
}

func (k *EnvironmentKey) Authenticate(r *http.Request) error {
	auth, err := k.resolve()
	if err != nil {
		return err
	}

	return auth(r)
}

// Check checks local configuration/syntax, not remote validity or entitlement.
func (k *EnvironmentKey) Check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	_, err := k.resolve()

	return err
}
