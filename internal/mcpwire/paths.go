// Package mcpwire defines internal MCP gateway routes shared by node and server.
package mcpwire

const Prefix = "/v1/mcp/"

func AccessPath(name string) string { return Prefix + name }

func GatewayPath(name string) string { return Prefix + name + "/http" }
