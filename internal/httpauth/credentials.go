// Package httpauth implements protocol-neutral HTTP credential validation and
// authentication. It does not depend on Alloy's public SDK packages.
package httpauth

import (
	"errors"
	"net/http"
	"strings"
)

// Validation errors contain no credential values. Public adapters may translate
// them into their existing, domain-specific setup messages.
var (
	ErrEmptyCredential   = errors.New("HTTP credential must be nonempty")
	ErrInvalidCredential = errors.New("HTTP credential must contain printable ASCII without whitespace")
	ErrEmptyHeader       = errors.New("HTTP credential header must be nonempty")
	ErrInvalidHeader     = errors.New("invalid HTTP credential header")
)

// ValidateToken accepts the printable, non-whitespace ASCII credentials used by
// Alloy's bearer-token and API-key helpers. It never includes values in errors.
func ValidateToken(token string) error {
	if token == "" {
		return ErrEmptyCredential
	}

	for _, c := range token {
		if c < 33 || c > 126 {
			return ErrInvalidCredential
		}
	}

	return nil
}

// BearerToken creates a concurrent-safe callback that replaces Authorization.
func BearerToken(token string) (func(*http.Request) error, error) {
	if err := ValidateToken(token); err != nil {
		return nil, err
	}

	return func(r *http.Request) error {
		r.Header.Set("Authorization", "Bearer "+token)
		return nil
	}, nil
}

// APIKey creates a concurrent-safe callback that replaces the selected header.
func APIKey(header, key string) (func(*http.Request) error, error) {
	if header == "" {
		return nil, ErrEmptyHeader
	}

	for _, c := range header {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || strings.ContainsRune("!#$%&'*+-.^_`|~", c)) {
			return nil, ErrInvalidHeader
		}
	}

	if err := ValidateToken(key); err != nil {
		return nil, err
	}

	return func(r *http.Request) error {
		r.Header.Set(header, key)
		return nil
	}, nil
}
