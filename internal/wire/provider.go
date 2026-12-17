package wire

const ProviderPrefix = "/alloy/providers/"

func ProviderAccessPath(name string) string {
	return ProviderPrefix + name
}

func ProviderGatewayPath(name string) string {
	return ProviderAccessPath(name) + "/http"
}
