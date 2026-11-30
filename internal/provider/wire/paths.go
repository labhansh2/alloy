// Package wire defines internal native-provider gateway paths.
package wire

const Prefix = "/alloy/providers/"

func AccessPath(name string) string {
	return Prefix + name
}

func GatewayPath(name string) string {
	return AccessPath(name) + "/http"
}
