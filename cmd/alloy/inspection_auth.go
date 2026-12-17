package main

import (
	"context"
	"errors"
	"fmt"

	"alloy/service"
)

// Local availability is sufficient for onboarding hints; this never probes or
// starts setup. Do not claim missing authority is a daemon startup failure.
func loginWarnings(views []serverOverview) []string {
	warnings := []string{}

	for _, view := range views {
		needed := false

		for _, entries := range [][]resourceView{view.Resources.Providers, view.Resources.HTTP, view.Resources.MCPs} {
			for _, entry := range entries {
				needed = needed || entry.Auth == "setup_required" || entry.Auth == "renewal_required"
			}
		}

		if !needed {
			continue
		}

		command := "alloy login"
		if len(views) > 1 {
			command += " --server " + view.Name
		}

		warnings = append(warnings, fmt.Sprintf("%s: login required. Run %s to configure.", view.Name, command))
	}

	return warnings
}

// Inspection may read local availability but never renew, discover, prompt, or
// contact upstreams. Liveness, configuration and auth availability are separate.
func (a *app) annotateAuth(ctx context.Context, cfg config, groups *resourceGroups) {
	states, err := authStates(ctx, a.root, cfg)
	fallback := "unknown"

	var failure *commandError
	if errors.As(err, &failure) && failure.Code == "definition_pending" {
		fallback = "pending_apply"
	}

	for _, entries := range [][]resourceView{groups.Providers, groups.HTTP, groups.MCPs} {
		for i := range entries {
			entries[i].Auth = fallback
			if entries[i].Details != nil {
				entries[i].Details["auth_availability_checked"] = err == nil
			}

			if status, exists := states[entries[i].Name]; err == nil && exists {
				entries[i].Auth = status.State
				if entries[i].Details != nil && status.Verification != nil {
					entries[i].Details["verification"] = status.Verification
				}
			}
		}
	}

	for i := range groups.AuthProfiles {
		entry := &groups.AuthProfiles[i]
		if _, selectionErr := resourceSelection(cfg, "auth/"+entry.Name); selectionErr != nil {
			entry.Auth = "unbound"
			continue
		}

		entry.Auth = fallback
		if status, exists := states["auth/"+entry.Name]; err == nil && exists {
			entry.Auth = status.State
		}
	}

	for i := range groups.HarnessProfiles {
		entry := &groups.HarnessProfiles[i]
		entry.Auth = fallback

		if err != nil {
			continue
		}

		profile := cfg.HarnessProfiles[entry.Name]
		dependencies := append([]string{profile.Provider}, profile.MCP...)
		entry.Auth = dependencyState(states, dependencies)
	}
}

func dependencyState(states map[string]service.Status, names []string) string {
	priority := map[string]int{"ready": 0, "not_required": 0, "renewal_required": 1, "unknown": 2, "setup_required": 3, "unavailable": 4}
	result := "ready"

	for _, name := range names {
		state := states[name].State
		if _, exists := priority[state]; !exists {
			state = "unknown"
		}

		if priority[state] > priority[result] {
			result = state
		}
	}

	return result
}
