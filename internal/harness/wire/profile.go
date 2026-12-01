// Package wire defines the private HTTP route for harness profile resolution.
package wire

import "alloy/internal/nodesession"

const (
	Prefix          = "/v1/harness/profiles/"
	MaxProfileBytes = 64 << 10
)

func ValidName(name string) bool {
	return name != "." && name != ".." && nodesession.ValidateName(name) == nil
}
