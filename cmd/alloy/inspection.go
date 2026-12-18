package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"alloy/internal/http/gateway"
	mcpproxy "alloy/internal/mcp/proxy"
)

type resourceView struct {
	Name     string         `json:"name"`
	Category string         `json:"category"`
	Auth     string         `json:"auth,omitempty"`
	Details  map[string]any `json:"details,omitempty"`
}

type resourceGroups struct {
	Providers       []resourceView   `json:"providers"`
	HTTP            []resourceView   `json:"http"`
	MCPs            []resourceView   `json:"mcps"`
	HarnessProfiles []resourceView   `json:"harness_profiles"`
	AuthProfiles    []resourceView   `json:"auth_profiles"`
	Supported       []capabilityView `json:"supported"`
}

type serverOverview struct {
	serverView
	Resources resourceGroups `json:"resources"`
	Nodes     []listedNode   `json:"nodes"`
}

func validateResourceArgs(group string, args []string) error {
	if len(args) == 0 || len(args) == 1 && args[0] == "list" {
		return nil
	}

	if len(args) == 2 && args[0] == "inspect" && args[1] != "" {
		return nil
	}

	return errors.New("usage: alloy <server> resources|providers|http|mcps|harness-profiles|auth-profiles [list|inspect <name>] [--details] [--json]")
}

func resourceCatalog(cfg config, details bool) resourceGroups {
	groups := resourceGroups{Providers: []resourceView{}, HTTP: []resourceView{}, MCPs: []resourceView{}, HarnessProfiles: []resourceView{}, AuthProfiles: []resourceView{}, Supported: supportedCapabilities(&cfg)}

	definition, err := cfg.Definition.Resolve()
	if err != nil {
		return groups
	}

	for _, name := range cfg.Resources {
		resource := definition.Resources[name]

		category := "providers"
		if resource.Kind == "mcp" {
			category = "mcps"
		} else if resource.Kind == "http" {
			category = "http"
		}

		v := resourceView{Name: name, Category: category, Auth: "not checked"}

		if details {
			auth := selectionAuth(cfg, name)

			method := auth.Driver
			if method == "" {
				method = auth.Mode
			}

			v.Details = map[string]any{"integration": resource.Adapter, "endpoint": resource.Endpoint, "authentication_method": method, "auth_availability_checked": false, "upstream_tested": false}
			if resource.Kind == "mcp" {
				v.Details["transport"] = "Streamable HTTP"
				v.Details["limits"] = map[string]any{"max_request_bytes": 1 << 20, "timeout_seconds": 300, "max_concurrent_requests": mcpproxy.DefaultConcurrentRequests, "max_sessions": 1024, "session_ttl_seconds": 1800}
			} else {
				v.Details["limits"] = map[string]any{"max_request_bytes": 1 << 20, "timeout_seconds": 60, "max_concurrent_requests": gateway.DefaultConcurrentRequests}
			}

			if resource.Limits != nil {
				limits := v.Details["limits"].(map[string]any)
				if resource.Limits.TimeoutSeconds != 0 {
					limits["timeout_seconds"] = resource.Limits.TimeoutSeconds
				}

				if resource.Limits.MaxConcurrentRequests != 0 {
					limits["max_concurrent_requests"] = resource.Limits.MaxConcurrentRequests
				}

				if resource.Limits.MaxRequestBytes != 0 {
					limits["max_request_bytes"] = resource.Limits.MaxRequestBytes
				}
			}
		}

		if category == "mcps" {
			groups.MCPs = append(groups.MCPs, v)
		} else if category == "http" {
			groups.HTTP = append(groups.HTTP, v)
		} else {
			groups.Providers = append(groups.Providers, v)
		}
	}

	for name, profile := range cfg.HarnessProfiles {
		v := resourceView{Name: name, Category: "harness_profiles"}

		if details {
			kind := "invalid"
			options := any(nil)

			if profile.Codex != nil {
				kind = "codex"
				options = profile.Codex
			}

			if profile.OpenCode != nil {
				kind = "opencode"
				options = profile.OpenCode
			}

			problems := []string{}
			if err := profile.Validate(); err != nil {
				problems = append(problems, err.Error())
			}

			if definition.Resources[profile.Provider].Kind != "provider" {
				problems = append(problems, "provider dependency is not configured")
			}

			for _, dep := range profile.MCP {
				if definition.Resources[dep].Kind != "mcp" {
					problems = append(problems, "MCP dependency is not configured: "+dep)
				}
			}

			v.Details = map[string]any{"harness": kind, "provider": profile.Provider, "mcps": profile.MCP, "options": options, "problems": problems}
		}

		groups.HarnessProfiles = append(groups.HarnessProfiles, v)
	}

	for _, name := range sortedKeys(definition.Auth) {
		auth := definition.Auth[name]

		view := resourceView{Name: name, Category: "auth_profiles", Auth: "unbound"}
		if details {
			view.Details = map[string]any{"driver": auth.Driver, "source": auth.Source, "shared_setup": true, "grants_access": false}
		}

		groups.AuthProfiles = append(groups.AuthProfiles, view)
	}

	for _, entries := range [][]resourceView{groups.Providers, groups.HTTP, groups.MCPs, groups.HarnessProfiles} {
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	}

	return groups
}

func (a *app) inspectResources(ctx context.Context, cfg config, group string, args []string) error {
	details := a.details || len(args) > 0 && args[0] == "inspect"

	groups := resourceCatalog(cfg, details)
	a.annotateAuth(ctx, cfg, &groups)

	if group == "resources" && (len(args) == 0 || args[0] != "inspect") {
		return a.output(groups, func() {
			if !details {
				fmt.Fprint(a.out, renderResources(groups, false, ""))
				return
			}

			for _, g := range []struct {
				name    string
				entries []resourceView
			}{{"Providers", groups.Providers}, {"HTTP connections", groups.HTTP}, {"MCP connections", groups.MCPs}, {"Harness profiles", groups.HarnessProfiles}, {"Auth profiles", groups.AuthProfiles}} {
				fmt.Fprintf(a.out, "%s  %d configured\n", g.name, len(g.entries))

				for _, entry := range g.entries {
					fmt.Fprint(a.out, renderResource(entry, true, "  "))
				}
			}

			fmt.Fprint(a.out, renderSupported(groups.Supported, true, ""))
		})
	}

	entries := groups.Providers
	if group == "http" {
		entries = groups.HTTP
	}

	if group == "mcps" {
		entries = groups.MCPs
	}

	if group == "harness-profiles" {
		entries = groups.HarnessProfiles
	}

	if group == "auth-profiles" {
		entries = groups.AuthProfiles
	}

	if group == "resources" {
		entries = append(append(append([]resourceView{}, groups.Providers...), groups.HTTP...), groups.MCPs...)
	}

	if len(args) > 0 && args[0] == "inspect" {
		for _, v := range entries {
			if v.Name == args[1] {
				return a.output(v, func() { fmt.Fprint(a.out, renderResource(v, true, "")) })
			}
		}

		return cliFailure("resource_not_found", "no configured "+group+" entry named "+args[1])
	}

	return a.output(entries, func() {
		if len(entries) == 0 {
			fmt.Fprintln(a.out, "No configured entries.")
		}

		for _, v := range entries {
			fmt.Fprint(a.out, renderResource(v, details, ""))
		}
	})
}

func (a *app) nodeSnapshot(ctx context.Context, cfg config) ([]listedNode, error) {
	state, err := a.nodeState(ctx, cfg)
	return state.Nodes, err
}

func (a *app) overview(ctx context.Context, server string) ([]serverOverview, error) {
	all, err := configs(a.root)
	if err != nil {
		return nil, err
	}

	result := []serverOverview{}

	for _, cfg := range all {
		if server != "" && cfg.Name != server {
			continue
		}

		if err := ctx.Err(); err != nil {
			return nil, err
		}

		nodes, err := a.nodeSnapshot(ctx, cfg)
		if err != nil {
			return nil, err
		}

		groups := resourceCatalog(cfg, false)
		a.annotateAuth(ctx, cfg, &groups)
		result = append(result, serverOverview{serverView: a.view(ctx, cfg.Name), Resources: groups, Nodes: nodes})
	}

	return result, nil
}

func (a *app) inspectServer(ctx context.Context, cfg config) error {
	views, err := a.overview(ctx, cfg.Name)
	if err != nil {
		return err
	}

	if len(views) == 0 {
		return cliFailure("server_not_found", "server is no longer configured")
	}

	a.warnings = loginWarnings(views)

	return a.output(views[0], func() { fmt.Fprint(a.out, renderOverview(views, a.details)) })
}

func renderOverview(views []serverOverview, details bool) string {
	var b strings.Builder

	if len(views) == 0 {
		return "No servers configured. Create one with alloy create.\n"
	}

	for i, v := range views {
		if i > 0 {
			b.WriteString("\n")
		}

		state := "○ stopped / unreachable"
		if v.Live {
			state = "● running"
		}

		fmt.Fprintf(&b, "%s  %s\n", safeText(v.Name), state)

		if details {
			fmt.Fprintf(&b, "  State directory  %s\n", safeText(v.Directory))
		}

		fmt.Fprint(&b, renderResources(v.Resources, details, "  "))
		b.WriteString("  Nodes\n")

		if len(v.Nodes) == 0 {
			b.WriteString("    none\n")
		}

		for _, n := range v.Nodes {
			state := "○ no tracked process"
			if n.Process == "running" {
				state = fmt.Sprintf("● running · %d instance(s)", len(n.Processes))
			} else if n.Live != nil && *n.Live {
				state = "● connected session"
			}

			if !n.Registered {
				state += " · unregistered"
			}

			fmt.Fprintf(&b, "    %s  %s\n", safeText(n.Name), state)

			if details {
				fmt.Fprintf(&b, "      Project  %s\n      Definition  %s\n", safeText(n.Directory), n.Definition)

				sessionState := "unknown (server unreachable)"
				if n.Live != nil {
					sessionState = fmt.Sprintf("%d observed", len(n.Sessions))
				}

				fmt.Fprintf(&b, "      Sessions  %s\n", sessionState)

				for _, p := range n.Processes {
					fmt.Fprintf(&b, "      PID %d · started %s\n", p.PID, p.StartedAt.Format("2006-01-02 15:04:05Z07:00"))
				}
			}
		}
	}

	for _, warning := range loginWarnings(views) {
		fmt.Fprintf(&b, "\n%s\n", safeText(warning))
	}

	return b.String()
}

func renderResources(groups resourceGroups, details bool, indent string) string {
	var b strings.Builder
	for _, group := range []struct {
		name    string
		entries []resourceView
	}{{"Providers", groups.Providers}, {"HTTP connections", groups.HTTP}, {"MCP connections", groups.MCPs}, {"Harness profiles", groups.HarnessProfiles}, {"Auth profiles", groups.AuthProfiles}} {
		fmt.Fprintf(&b, "%s%s  %d configured\n", indent, group.name, len(group.entries))

		if details {
			for _, v := range group.entries {
				// Server-level details expand names, not every profile's options.
				fmt.Fprintf(&b, "%s  %s  %s\n", indent, safeText(v.Name), safeText(v.Auth))
			}
		}
	}

	b.WriteString(renderSupported(groups.Supported, details, indent))

	return b.String()
}

func renderSupported(entries []capabilityView, details bool, indent string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%sSupported integrations  %d (not automatically configured or authenticated)\n", indent, len(entries))

	if details {
		for _, entry := range entries {
			state := "not configured"
			if entry.Configured != nil && *entry.Configured {
				state = "configured"
			}

			fmt.Fprintf(&b, "%s  %s  %s\n", indent, entry.ID, state)
		}
	}

	return b.String()
}

func renderResource(v resourceView, details bool, indent string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s%s\n", indent, safeText(v.Name))

	if v.Auth != "" {
		fmt.Fprintf(&b, "%s  Authentication  %s\n", indent, v.Auth)
	}

	if details {
		data, _ := json.MarshalIndent(safeOutput(v.Details), indent+"  ", "  ")
		fmt.Fprintf(&b, "%s  %s\n", indent, data)
	}

	return b.String()
}

var credentialPattern = regexp.MustCompile(`(?i)(bearer\s+[^\s"']+|sk-[a-z0-9_-]+)`)

func colorsEnabled() bool {
	_, disabled := os.LookupEnv("NO_COLOR")
	return !disabled && os.Getenv("TERM") != "dumb"
}

func safeText(value string) string {
	value = credentialPattern.ReplaceAllString(value, "[redacted]")

	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}

		return r
	}, value)
	if strings.HasPrefix(value, "https://") || strings.HasPrefix(value, "http://") {
		if u, err := url.Parse(value); err == nil {
			u.User = nil
			u.RawQuery = ""
			u.Fragment = ""
			value = u.String()
		}
	}

	return value
}

func safeOutput(value any) any {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil
	}

	var raw any
	if json.Unmarshal(encoded, &raw) != nil {
		return nil
	}

	var visit func(any) any

	visit = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			for k, v := range x {
				lower := strings.ToLower(k)
				if lower == "token" || lower == "control_token" || lower == "password" || lower == "secret" || lower == "api_key" || lower == "authorization" || lower == "access_token" || lower == "refresh_token" || lower == "client_secret" || lower == "client_token" || lower == "apikey" {
					x[k] = "[redacted]"
					continue
				}

				if lower == "command" {
					if argv, ok := v.([]any); ok {
						redactNext := false

						for i, arg := range argv {
							s, ok := arg.(string)
							if !ok {
								continue
							}

							if redactNext {
								argv[i] = "[redacted]"
								redactNext = false

								continue
							}

							l := strings.ToLower(s)
							if strings.HasPrefix(l, "--") && (strings.Contains(l, "token") || strings.Contains(l, "key") || strings.Contains(l, "password") || strings.Contains(l, "secret")) {
								if j := strings.Index(s, "="); j >= 0 {
									argv[i] = s[:j] + "=[redacted]"
								} else {
									redactNext = true
								}

								continue
							}

							argv[i] = safeText(s)
						}

						x[k] = argv

						continue
					}
				}

				x[k] = visit(v)
			}

			return x
		case []any:
			for i, v := range x {
				x[i] = visit(v)
			}

			return x
		case string:
			return safeText(x)
		default:
			return v
		}
	}

	return visit(raw)
}
