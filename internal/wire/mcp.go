package wire

const MCPPrefix = "/v1/mcp/"

func MCPAccessPath(name string) string { return MCPPrefix + name }

func MCPGatewayPath(name string) string { return MCPPrefix + name + "/http" }
