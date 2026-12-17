package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"alloy/internal/localstate"
	"alloy/internal/provider/presets"
	"alloy/provider/openai"

	"charm.land/huh/v2"
)

type capabilityView struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Supported   bool     `json:"supported"`
	Configured  *bool    `json:"configured,omitempty"`
	Instances   []string `json:"instances,omitempty"`
	AuthMethods []string `json:"auth_methods,omitempty"`
}

// This describes supported adapters, not automatically registered connections,
// logged-in accounts, installed harnesses, or verified upstream availability.
func supportedCapabilities(cfg *config) []capabilityView {
	entries := []capabilityView{
		{ID: "custom", Kind: "provider", AuthMethods: []string{"api_key", "oauth", "none"}},
		{ID: "http", Kind: "http", AuthMethods: []string{"api_key", "oauth", "none"}},
		{ID: "mcp", Kind: "mcp", AuthMethods: []string{"native", "api_key", "mcp_oauth", "none"}},
		{ID: "codex", Kind: "harness"},
		{ID: "opencode", Kind: "harness"},
	}

	for _, adapter := range presets.Names() {
		methods := []string{"api_key"}
		if adapter == presets.OpenAI {
			methods = append(methods, openai.SIWCDriver)
		}

		entries = append(entries, capabilityView{ID: "alloy." + adapter, Kind: "provider", AuthMethods: methods})
	}

	for i := range entries {
		entry := &entries[i]
		entry.Supported = true

		if cfg == nil {
			continue
		}

		entry.Instances = []string{}

		d, err := cfg.Definition.Resolve()
		if err != nil {
			continue
		}

		for _, name := range sortedKeys(d.Resources) {
			r := d.Resources[name]

			adapter := strings.TrimPrefix(entry.ID, "alloy.")
			if entry.ID == "custom" {
				adapter = ""
			}

			match := r.Kind == entry.Kind && (r.Kind != "provider" || r.Adapter == adapter)
			if match {
				entry.Instances = append(entry.Instances, name)
			}
		}

		for _, name := range sortedKeys(d.HarnessProfiles) {
			h := d.HarnessProfiles[name]
			if entry.ID == "codex" && h.Codex != nil || entry.ID == "opencode" && h.OpenCode != nil {
				entry.Instances = append(entry.Instances, name)
			}
		}

		configured := len(entry.Instances) > 0
		entry.Configured = &configured
	}

	return entries
}

func (a *app) catalog(args []string) error {
	if len(args) > 0 {
		return cliFailure("invalid_arguments", "usage: alloy catalog [--json]; supported integrations are not automatically configured")
	}

	a.kind = "capability.catalog"

	return a.output(supportedCapabilities(nil), func() {
		fmt.Fprintln(a.out, "Supported integrations (not automatically configured or authenticated):")

		for _, entry := range supportedCapabilities(nil) {
			fmt.Fprintf(a.out, "  %s  %s\n", entry.Kind, entry.ID)
		}
	})
}

func globalServerGroup(group string) bool {
	return authorGroup(group) || group == "services" || group == "login" || group == "logout" || group == "verify"
}

func splitServerOption(args []string) ([]string, string, error) {
	filtered := make([]string, 0, len(args))
	server := ""

	for i := 0; i < len(args); i++ {
		if args[i] != "--server" {
			filtered = append(filtered, args[i])
			continue
		}

		if server != "" || i+1 == len(args) || localstate.ValidateName(args[i+1]) != nil {
			return nil, "", cliFailure("invalid_arguments", "use --server <name> once")
		}

		i++
		server = args[i]
	}

	return filtered, server, nil
}

func (a *app) selectAuthorServer(ctx context.Context, explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}

	all, err := configs(a.root)
	if err != nil {
		return "", err
	}

	if len(all) == 0 {
		return "", cliFailure("server_not_found", "no local server is configured; run alloy to initialize one or alloy create explicitly")
	}

	if len(all) == 1 {
		return all[0].Name, nil
	}

	if !a.interactive() {
		return "", cliFailure("server_selection_required", "several servers are configured; select --server <name>")
	}

	options := make([]huh.Option[string], 0, len(all))
	for _, cfg := range all {
		options = append(options, huh.NewOption(cfg.Name, cfg.Name))
	}

	selected := ""

	err = huh.NewForm(huh.NewGroup(huh.NewSelect[string]().Title("Select server").Options(options...).Value(&selected))).WithInput(a.in).WithOutput(a.out).RunWithContext(ctx)
	if err != nil {
		return "", err
	}

	if selected == "" {
		return "", errors.New("server selection cancelled")
	}

	return selected, nil
}
