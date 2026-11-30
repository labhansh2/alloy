// Package wire defines internal MCP gateway routes shared by node and server.
package wire

const Prefix = "/v1/mcp/"

const EndpointHeader = "Alloy-MCP-Endpoint"

func AccessPath(name string) string { return Prefix + name }

func GatewayPath(name string) string { return Prefix + name + "/http" }
