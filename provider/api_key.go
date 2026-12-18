package provider

import (
	"errors"

	upstream "alloy/internal/http"
)

// APIKey applies a server-owned key in the given HTTP header. Use BearerToken
// for Authorization: Bearer credentials instead. The key must be nonempty
// printable ASCII without whitespace. Header names must be valid HTTP tokens
// and cannot use reserved transport, cookie, or forwarding headers.
// It neither obtains nor persists credentials, and does not implement login.
func APIKey(header, key string) (Authenticator, error) {
	auth, err := upstream.APIKey(header, key)
	switch err {
	case upstream.ErrEmptyHeader:
		return nil, errors.New("provider API key header must be nonempty")
	case upstream.ErrInvalidHeader:
		return nil, errors.New("invalid provider API key header")
	case upstream.ErrEmptyCredential:
		return nil, errors.New("provider API key must be nonempty")
	case upstream.ErrInvalidCredential:
		return nil, errors.New("invalid provider API key")
	default:
		return auth, err
	}
}
