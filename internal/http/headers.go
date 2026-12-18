package http

import (
	"net/http"
	"strings"
)

func validateHeaderName(name string) error {
	if name == "" {
		return ErrEmptyHeader
	}

	for _, c := range name {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || strings.ContainsRune("!#$%&'*+-.^_`|~", c)) {
			return ErrInvalidHeader
		}
	}

	return nil
}

// ValidateCredentialHeader permits Authorization and vendor key headers but
// rejects collisions with transport, cookie, and forwarding metadata.
func ValidateCredentialHeader(name string) error {
	if err := validateHeaderName(name); err != nil {
		return err
	}

	if reservedCredentialHeader(name) {
		return ErrInvalidHeader
	}

	return nil
}

func reservedCredentialHeader(name string) bool {
	switch strings.ToLower(name) {
	case "host", "content-length", "content-type", "content-encoding", "connection",
		"upgrade", "transfer-encoding", "trailer", "te", "keep-alive", "expect", "http2-settings",
		"proxy-authorization", "proxy-authenticate", "proxy-connection", "www-authenticate",
		"cookie", "cookie2", "set-cookie", "set-cookie2":
		return true
	}

	return forwardingHeader(name) || strings.HasPrefix(strings.ToLower(name), "sec-")
}

func forwardingHeader(name string) bool {
	name = strings.ToLower(name)
	switch name {
	case "forwarded", "via", "x-forwarded", "x-original-for", "x-original-host", "x-original-proto",
		"client-ip", "x-real-ip", "x-client-ip", "x-cluster-client-ip", "true-client-ip",
		"cf-connecting-ip", "cf-connecting-ipv6":
		return true
	}

	return strings.HasPrefix(name, "x-forwarded-") || strings.HasPrefix(name, "x-original-forwarded-")
}

// StripCallerAuthority removes common ambient and Alloy credentials before an
// upstream adapter supplies its own authority. Adapters own vendor query/header
// credentials beyond this common set.
func StripCallerAuthority(header http.Header) {
	for name := range header {
		switch http.CanonicalHeaderKey(name) {
		case "Authorization", "Proxy-Authorization", "Cookie", "Cookie2", "X-Api-Key", "Api-Key", "X-Goog-Api-Key":
			delete(header, name)
		default:
			if forwardingHeader(name) {
				delete(header, name)
			}
		}
	}
}
