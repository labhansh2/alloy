package auth

import upstream "alloy/internal/http"

// SetupRequirement contains only a closed, safe reason code. Discovery URLs,
// authorization links, upstream response bodies, and credentials are excluded.
type SetupRequirement struct{ code string }

func (e *SetupRequirement) Code() string {
	switch e.code {
	case "issuer_approval_required", "client_registration_required":
		return e.code
	default:
		return "setup_required"
	}
}

func (e *SetupRequirement) Error() string {
	switch e.Code() {
	case "issuer_approval_required":
		return "MCP issuer approval required: configure auth.driver=mcp_oauth and an explicitly approved auth.issuer"
	case "client_registration_required":
		return "MCP public client registration required: configure auth.client_id and auth.redirect_url for a registered public client"
	default:
		return "explicit MCP authentication setup is required"
	}
}

func (e *SetupRequirement) Unwrap() error { return upstream.ErrLoginRequired }
