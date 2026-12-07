package main

import (
	"encoding/json"
	"fmt"
	"os"

	"alloy/internal/serverdefinition"
)

const definitionHelp = `Alloy server definitions

  alloy definition validate <server.json> [--json]
  alloy definition schema [--json]

Validate a versioned definition without login, credential access, upstream
requests, or server registration. This does not apply or start the definition.
Schema writes editor JSON Schema to stdout; --json wraps it in a CLI document.
`

// definitions is dispatched before private state inspection: validation must
// not create first-use state or prune the existing server location registry.
func (a *app) definitions(args []string) error {
	if len(args) == 1 && args[0] == "schema" {
		a.kind = "definition.schema"
		if a.json {
			// This is a static embedded schema, never user/runtime data. Keep
			// integer bounds exact instead of round-tripping through float64
			// in the inspection redactor.
			a.emitted = true
			return json.NewEncoder(a.out).Encode(envelope{SchemaVersion: 1, Kind: a.kind, Data: json.RawMessage(serverdefinition.Schema()), Warnings: []string{}})
		}

		return a.output(json.RawMessage(serverdefinition.Schema()), func() {
			fmt.Fprintln(a.out, string(serverdefinition.Schema()))
		})
	}

	if len(args) != 2 || args[0] != "validate" {
		return cliFailure("invalid_arguments", definitionHelp)
	}

	a.kind = "definition.validation"

	file, err := os.Open(args[1])
	if err != nil {
		return cliFailure("definition_invalid", "cannot open definition file")
	}
	defer file.Close()

	definition, err := serverdefinition.Decode(file)
	if err != nil {
		return cliFailure("definition_invalid", err.Error())
	}

	return a.output(struct {
		Valid         bool   `json:"valid"`
		Name          string `json:"name"`
		SchemaVersion int    `json:"schema_version"`
	}{true, definition.Name, definition.SchemaVersion}, func() {
		fmt.Fprintf(a.out, "definition %s is valid (schema v%d); not applied\n", definition.Name, definition.SchemaVersion)
	})
}
