package wire

const MCPPrefix = "/v1/mcp/"

const MCPEndpointHeader = "Alloy-MCP-Endpoint"

func MCPAccessPath(name string) string { return MCPPrefix + name }

func MCPGatewayPath(name string) string { return MCPPrefix + name + "/http" }
