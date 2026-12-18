package main

import (
	"errors"
	"strconv"
	"strings"
	"time"

	upstream "alloy/internal/http"
	"alloy/internal/nodesession"
	"alloy/internal/serverdefinition"
)

type authorArgs struct {
	group, verb, name string
	flags             map[string][]string
}

func authorGroup(group string) bool {
	switch group {
	case "resources", "providers", "http", "mcps", "harness-profiles", "auth-profiles":
		return true
	}

	return false
}

func authorVerb(args []string) bool {
	return len(args) > 0 && (args[0] == "add" || args[0] == "update" || args[0] == "remove")
}

func parseAuthorArgs(group string, args []string) (authorArgs, error) {
	op := authorArgs{group: group, flags: make(map[string][]string)}
	if !authorGroup(group) || len(args) < 2 || !authorVerb(args) || !entryName(args[1]) {
		return op, cliFailure("invalid_arguments", "use add|update|remove <name>; see group --help")
	}

	op.verb, op.name = args[0], args[1]
	if op.verb == "remove" && len(args) != 2 {
		return op, cliFailure("invalid_arguments", "remove accepts only a name; dependent references must be updated explicitly")
	}

	allowed := "use kind adapter name endpoint timeout max-request-bytes max-concurrent-requests auth auth-profile source env header setup-url issuer authorization-url token-url client-id redirect-url scope resource resource-metadata-url introspection-url identity-field clear-scopes set-header strip-header strip-query clear-set-headers clear-strip-headers clear-strip-query verify-path verify-method clear-verify"
	if group == "auth-profiles" {
		allowed = "auth source env header setup-url issuer authorization-url token-url client-id redirect-url scope resource resource-metadata-url introspection-url identity-field clear-scopes"
	}

	if group == "harness-profiles" {
		allowed = "harness provider mcp model api sandbox-mode approval-policy web-search-mode disable-shell enable-shell clear-mcp"
	}

	for i := 2; i < len(args); i++ {
		flag := strings.TrimPrefix(args[i], "--")
		if flag == args[i] || !strings.Contains(" "+allowed+" ", " "+flag+" ") {
			return op, cliFailure("invalid_arguments", "unknown authoring option; secret values are never accepted as options")
		}

		boolean := flag == "disable-shell" || flag == "enable-shell" || strings.HasPrefix(flag, "clear-")

		repeat := flag == "mcp" || flag == "scope" || flag == "identity-field" || flag == "set-header" || flag == "strip-header" || flag == "strip-query"
		if _, exists := op.flags[flag]; exists && !repeat {
			return op, cliFailure("invalid_arguments", "option may be supplied only once")
		}

		value := "true"

		if !boolean {
			if i+1 == len(args) || strings.HasPrefix(args[i+1], "--") {
				return op, cliFailure("invalid_arguments", "option requires a value")
			}

			i++

			value = args[i]
			if value == "" {
				return op, cliFailure("invalid_arguments", "option values must not be empty")
			}
		}

		op.flags[flag] = append(op.flags[flag], value)
	}

	if op.has("name") && (group != "providers" || op.verb != "add" || !entryName(op.one("name"))) {
		return op, cliFailure("invalid_arguments", "--name is a provider-add alias; update/remove address the existing alias")
	}

	if kind := map[string]string{"providers": "provider", "http": "http", "mcps": "mcp"}[group]; kind != "" && op.has("kind") && op.one("kind") != kind {
		return op, cliFailure("invalid_arguments", "--kind conflicts with the selected group")
	}

	if op.verb == "update" && len(op.flags) == 0 {
		return op, cliFailure("invalid_arguments", "update requires explicit changes")
	}

	if op.has("disable-shell") && op.has("enable-shell") || op.has("clear-mcp") && op.has("mcp") || op.has("clear-scopes") && op.has("scope") {
		return op, cliFailure("invalid_arguments", "conflicting authoring options")
	}

	for clear, value := range map[string]string{"clear-set-headers": "set-header", "clear-strip-headers": "strip-header", "clear-strip-query": "strip-query", "clear-verify": "verify-path"} {
		if op.has(clear) && (op.has(value) || clear == "clear-verify" && op.has("verify-method")) {
			return op, cliFailure("invalid_arguments", "conflicting clear and replacement options")
		}
	}

	return op, nil
}

func entryName(name string) bool {
	return name != "." && name != ".." && nodesession.ValidateName(name) == nil
}

func (op authorArgs) has(flag string) bool { _, exists := op.flags[flag]; return exists }
func (op authorArgs) one(flag string) string {
	if values := op.flags[flag]; len(values) > 0 {
		return values[0]
	}

	return ""
}

func (op authorArgs) changesAuthentication() bool {
	authFlags := []string{"auth", "auth-profile", "source", "env", "header", "setup-url", "issuer", "authorization-url", "token-url", "client-id", "redirect-url", "scope", "resource", "resource-metadata-url", "introspection-url", "identity-field", "clear-scopes"}

	for _, flag := range authFlags {
		if op.has(flag) {
			return true
		}
	}

	return false
}

func (op authorArgs) authentication(previous *serverdefinition.Auth) (*serverdefinition.Auth, error) {
	if !op.changesAuthentication() {
		return previous, nil
	}

	a := serverdefinition.Auth{}
	if previous != nil {
		a = *previous
	}

	if op.has("auth") && op.has("auth-profile") {
		return nil, errors.New("select --auth or --auth-profile, not both")
	}

	if op.has("auth") {
		a = serverdefinition.Auth{Driver: op.one("auth")}
		switch a.Driver {
		case "none":
			a = serverdefinition.Auth{Mode: "none"}
		case "native":
			a = serverdefinition.Auth{Mode: "mcp_native"}
		}
	}

	if op.has("auth-profile") {
		a = serverdefinition.Auth{Profile: op.one("auth-profile")}
	}

	if op.has("env") || op.has("source") {
		source := serverdefinition.Source{Type: op.one("source")}
		if op.has("env") {
			source.Env = op.one("env")
			if source.Type == "" {
				source.Type = "environment"
			}
		}

		a.Source = &source
	}

	if op.has("header") {
		a.Apply = &serverdefinition.Application{Type: "header", Name: op.one("header")}
	}

	if op.has("setup-url") {
		a.Setup = &serverdefinition.Setup{URL: op.one("setup-url")}
	}

	for _, field := range []struct {
		flag   string
		target *string
	}{
		{"issuer", &a.Issuer}, {"authorization-url", &a.AuthorizationURL}, {"token-url", &a.TokenURL}, {"client-id", &a.ClientID}, {"redirect-url", &a.RedirectURL}, {"resource", &a.Resource}, {"resource-metadata-url", &a.ResourceMetadataURL}, {"introspection-url", &a.IntrospectionURL},
	} {
		if op.has(field.flag) {
			*field.target = op.one(field.flag)
		}
	}

	if op.has("scope") {
		a.Scopes = append([]string(nil), op.flags["scope"]...)
	}

	if op.has("clear-scopes") {
		a.Scopes = nil
	}

	if op.has("identity-field") {
		a.IdentityFields = append([]string(nil), op.flags["identity-field"]...)
	}

	return &a, nil
}

func (op authorArgs) resource(previous serverdefinition.Resource) (string, serverdefinition.Resource, error) {
	name := op.name
	r := previous

	if op.verb == "add" && op.group == "providers" && !op.has("use") && !op.has("adapter") {
		use := "alloy." + op.name
		if serverdefinition.PresetAuth(use) != nil {
			r = serverdefinition.Resource{Use: use}
		}
	}

	if op.has("name") {
		name = op.one("name")
	}

	if op.has("use") {
		if op.has("kind") || op.has("adapter") {
			return name, r, errors.New("--use selects kind/adapter; do not supply competing defaults")
		}

		r.Use = op.one("use")
		r.Kind, r.Adapter = "", ""
	}

	if op.has("kind") {
		r.Kind = op.one("kind")
	}

	if op.has("adapter") {
		r.Adapter = op.one("adapter")
		r.Use = ""
	}

	switch op.group {
	case "providers":
		if r.Use == "" {
			r.Kind = "provider"
		}
	case "http":
		r.Kind = "http"
	case "mcps":
		r.Kind = "mcp"
	}

	if op.has("endpoint") {
		r.Endpoint = op.one("endpoint")
	}

	if op.has("max-concurrent-requests") || op.has("timeout") || op.has("max-request-bytes") {
		limits := serverdefinition.Limits{}
		if r.Limits != nil {
			limits = *r.Limits
		}

		if op.has("timeout") {
			d, err := time.ParseDuration(op.one("timeout"))
			if err != nil || d < 0 || d%time.Second != 0 {
				return name, r, errors.New("--timeout requires a nonnegative whole-second duration, such as 30s")
			}

			limits.TimeoutSeconds = int64(d / time.Second)
		}

		if op.has("max-request-bytes") {
			n, err := strconv.ParseInt(op.one("max-request-bytes"), 10, 64)
			if err != nil || n < 0 {
				return name, r, errors.New("--max-request-bytes requires a nonnegative integer")
			}

			limits.MaxRequestBytes = n
		}

		if op.has("max-concurrent-requests") {
			n, err := strconv.Atoi(op.one("max-concurrent-requests"))
			if err != nil {
				return name, r, errors.New("--max-concurrent-requests requires an integer")
			}

			limits.MaxConcurrentRequests = n
		}

		r.Limits = &limits
	}

	baseAuth := r.Auth
	if baseAuth == nil && op.changesAuthentication() {
		baseAuth = serverdefinition.PresetAuth(r.Use)
	}

	auth, err := op.authentication(baseAuth)

	r.Auth = auth
	if err != nil {
		return name, r, err
	}

	policy := upstream.RequestPolicy{}
	if r.Request != nil {
		policy = *r.Request
	}

	if op.has("set-header") {
		policy.SetHeaders = make(map[string]string)

		for _, entry := range op.flags["set-header"] {
			key, value, ok := strings.Cut(entry, "=")
			if !ok {
				return name, r, errors.New("--set-header requires a nonsecret NAME=VALUE")
			}

			for existing := range policy.SetHeaders {
				if strings.EqualFold(existing, key) {
					return name, r, errors.New("duplicate static header")
				}
			}

			policy.SetHeaders[key] = value
		}
	}

	if op.has("clear-set-headers") {
		policy.SetHeaders = nil
	}

	if op.has("strip-header") {
		policy.StripHeaders = append([]string(nil), op.flags["strip-header"]...)
	}

	if op.has("clear-strip-headers") {
		policy.StripHeaders = nil
	}

	if op.has("strip-query") {
		policy.StripQuery = append([]string(nil), op.flags["strip-query"]...)
	}

	if op.has("clear-strip-query") {
		policy.StripQuery = nil
	}

	if op.has("set-header") || op.has("strip-header") || op.has("strip-query") || op.has("clear-set-headers") || op.has("clear-strip-headers") || op.has("clear-strip-query") {
		r.Request = &policy
	}

	if op.has("verify-path") || op.has("verify-method") {
		verify := upstream.Verification{}
		if r.Verify != nil {
			verify = *r.Verify
		}

		if op.has("verify-path") {
			verify.Path = op.one("verify-path")
		}

		if op.has("verify-method") {
			verify.Method = op.one("verify-method")
		}

		r.Verify = &verify
	}

	if op.has("clear-verify") {
		r.Verify = nil
	}

	return name, r, err
}

func (op authorArgs) harness(previous serverdefinition.Harness) (serverdefinition.Harness, error) {
	h := previous

	if op.has("harness") {
		switch op.one("harness") {
		case "codex":
			h.OpenCode = nil
			if h.Codex == nil {
				h.Codex = &serverdefinition.CodexOptions{}
			}
		case "opencode":
			h.Codex = nil
			if h.OpenCode == nil {
				h.OpenCode = &serverdefinition.OpenCodeOptions{}
			}
		default:
			return h, errors.New("supported harnesses are codex and opencode")
		}
	}

	if op.has("provider") {
		h.Provider = op.one("provider")
	}

	if op.has("mcp") {
		h.MCP = append([]string(nil), op.flags["mcp"]...)
	}

	if op.has("clear-mcp") {
		h.MCP = nil
	}

	if h.Codex != nil {
		if op.has("api") {
			return h, errors.New("--api is an OpenCode option")
		}

		options := *h.Codex
		for _, field := range []struct {
			flag   string
			target *string
		}{{"model", &options.Model}, {"sandbox-mode", &options.SandboxMode}, {"approval-policy", &options.ApprovalPolicy}, {"web-search-mode", &options.WebSearchMode}} {
			if op.has(field.flag) {
				*field.target = op.one(field.flag)
			}
		}

		if op.has("disable-shell") {
			options.DisableShell = true
		}

		if op.has("enable-shell") {
			options.DisableShell = false
		}

		h.Codex = &options
	} else if h.OpenCode != nil {
		for _, flag := range []string{"sandbox-mode", "approval-policy", "web-search-mode", "disable-shell", "enable-shell"} {
			if op.has(flag) {
				return h, errors.New("codex options cannot be applied to opencode")
			}
		}

		options := *h.OpenCode
		if op.has("model") {
			options.Model = op.one("model")
		}

		if op.has("api") {
			options.API = op.one("api")
		}

		h.OpenCode = &options
	}

	return h, nil
}
