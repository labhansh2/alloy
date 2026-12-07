package serverdefinition

import (
	_ "embed"
	"slices"
)

//go:embed schema.json
var schema []byte

// Schema returns an owned copy of the editor schema. Semantic checks such as
// cross-resource references and approved endpoint origins remain Go-owned.
func Schema() []byte { return slices.Clone(schema) }
