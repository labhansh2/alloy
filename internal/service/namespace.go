// Package service contains private, pure service identity helpers.
package service

import (
	"crypto/sha256"
	"encoding/hex"
)

// StorageIntegration keeps independent profile locks and stable opaque storage
// locations. Callers supply the private server namespace and account separately.
func StorageIntegration(id string) string {
	digest := sha256.Sum256([]byte(id))
	return "service-" + hex.EncodeToString(digest[:])
}
