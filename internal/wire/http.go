package wire

const HTTPPrefix = "/alloy/http/"

func HTTPAccessPath(name string) string  { return HTTPPrefix + name }
func HTTPGatewayPath(name string) string { return HTTPAccessPath(name) + "/http" }
