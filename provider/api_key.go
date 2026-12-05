package provider

import (
	"errors"

	httpauth "alloy/internal/http"
)

// APIKey applies a server-owned key in the given HTTP header. Use BearerToken
// for Authorization: Bearer credentials instead. The key must be nonempty
// printable ASCII without whitespace. Header names must be valid HTTP tokens.
// It neither obtains nor persists credentials, and does not implement login.
func APIKey(header, key string) (Authenticator, error) {
	auth, err := httpauth.APIKey(header, key)
	switch err {
	case httpauth.ErrEmptyHeader:
		return nil, errors.New("provider API key header must be nonempty")
	case httpauth.ErrInvalidHeader:
		return nil, errors.New("invalid provider API key header")
	case httpauth.ErrEmptyCredential:
		return nil, errors.New("provider API key must be nonempty")
	case httpauth.ErrInvalidCredential:
		return nil, errors.New("invalid provider API key")
	default:
		return auth, err
	}
}
