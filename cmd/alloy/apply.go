package main

import (
	"alloy/internal/serverdefinition"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
)

func definitionRevision(d serverdefinition.Definition) string {
	data, _ := json.Marshal(d)
	digest := sha256.Sum256(data)

	return hex.EncodeToString(digest[:])
}

func (a *app) configure(ctx context.Context, cfg config, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return cliFailure("definition_invalid", "cannot open candidate definition")
	}
	defer file.Close()

	candidate, err := serverdefinition.Decode(file)
	if err != nil {
		return cliFailure("definition_invalid", err.Error())
	}

	if candidate.Name != cfg.Name {
		return cliFailure("definition_invalid", "candidate name must match the registered server; copying a definition does not copy its private identity")
	}

	if _, err := a.saveCandidate(cfg, candidate); err != nil {
		return err
	}

	return a.output(map[string]any{"saved": true, "applied": false, "revision": definitionRevision(candidate)}, func() {
		fmt.Fprintf(a.out, "Saved definition; run %s apply to restart with these changes.\n", serverCLI(cfg.Name))
	})
}

func (a *app) apply(ctx context.Context, cfg config) error {
	// Both full semantic validation and runtime adapter construction happen
	// before stop. No auth inspection, renewal, login, or upstream calls occur.
	if _, err := compose(cfg); err != nil {
		return cliFailure("definition_invalid", err.Error())
	}

	if err := setExplicitStop(a.root, cfg.Name, false); err != nil {
		return err
	}

	if err := stop(ctx, a.root, cfg.Name); err != nil {
		return err
	}

	if err := startConfig(ctx, a.root, cfg); err != nil {
		return fmt.Errorf("activation failed; candidate retained and last-applied.json is available for recovery: %w", err)
	}

	return a.output(a.view(ctx, cfg.Name), func() {
		fmt.Fprintln(a.out, "Applied definition by restarting the server; existing SDK bindings must be resolved again.")
	})
}
