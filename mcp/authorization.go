package mcp

// Authorization declares MCP-specific resource-bound OAuth. Source/storage is
// supplied by the server; discovery and protocol policy remain owned by MCP.
type Authorization struct {
	Issuer              string
	ResourceMetadataURL string
	ClientID            string
	RedirectURL         string
	Scopes              []string
	IntrospectionURL    string
	IdentityFields      []string
}

func (Authorization) AuthMethod() string { return "mcp_oauth" }
