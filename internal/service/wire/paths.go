// Package wire defines private node/server HTTP connection routes.
package wire

const Prefix = "/alloy/http/"

func AccessPath(name string) string  { return Prefix + name }
func GatewayPath(name string) string { return AccessPath(name) + "/http" }
