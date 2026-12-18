package mcp

import (
	"errors"
	"net/http"
	"strings"

	upstream "alloy/internal/http"
)

const SessionHeader = "Mcp-Session-Id"

// ProtocolHeader identifies the headers carried by the MCP request allowlist.
// Authentication must preserve these fields, including their absence.
func ProtocolHeader(name string) bool {
	switch http.CanonicalHeaderKey(name) {
	case SessionHeader, "Accept", "Content-Type", "Content-Encoding",
		"Mcp-Protocol-Version", "Mcp-Method", "Mcp-Name", "Last-Event-Id":
		return true
	default:
		return strings.HasPrefix(strings.ToLower(name), "mcp-param-")
	}
}

func ValidateCredentialHeader(name string) error {
	if err := upstream.ValidateCredentialHeader(name); err != nil {
		return err
	}

	if ProtocolHeader(name) {
		return errors.New("API key cannot use an MCP protocol header")
	}

	return nil
}
