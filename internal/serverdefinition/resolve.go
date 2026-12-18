package serverdefinition

import (
	"encoding/json"
	"maps"
	"math"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	upstream "alloy/internal/http"
	"alloy/internal/http/gateway"
	"alloy/internal/localstate"
	mcpheaders "alloy/internal/mcp"
	"alloy/internal/provider/presets"
)

var namePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

var environmentPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validName(name string) bool {
	return namePattern.MatchString(name) && name != "." && name != ".."
}

func ordered[V any](values map[string]V) []string {
	return slices.Sorted(maps.Keys(values))
}

// Resolve expands presets/defaults and checks all references without reading
// environment variables, opening stores, or contacting endpoints. The result
// owns its data. Resource aliases remain independent credential-binding IDs.
func (d Definition) Resolve() (Definition, error) {
	if d.SchemaVersion != Version {
		return Definition{}, invalid("$.schema_version", "unsupported schema version")
	}

	if localstate.ValidateName(d.Name) != nil {
		return Definition{}, invalid("$.name", "invalid server name")
	}

	if d.Access.Mode != "same_user" {
		return Definition{}, invalid("$.access.mode", "explicit same_user access is required")
	}

	if d.Resources == nil {
		return Definition{}, invalid("$.resources", "resources object is required; it may be empty")
	}

	resolved := clone(d)
	for _, name := range ordered(resolved.Auth) {
		path := "$.auth." + name
		if !validName(name) {
			return Definition{}, invalid("$.auth", "invalid profile name")
		}

		auth := resolved.Auth[name]
		if auth.Profile != "" || auth.Mode != "" {
			return Definition{}, invalid(path, "named profiles require a concrete authentication driver")
		}

		if err := normalizeAuth(&auth, path); err != nil {
			return Definition{}, err
		}

		resolved.Auth[name] = auth
	}

	bindings := make(map[string]string)

	for _, name := range ordered(resolved.Resources) {
		path := "$.resources." + name
		if !validName(name) {
			return Definition{}, invalid("$.resources", "invalid resource name")
		}

		r := resolved.Resources[name]
		if err := expand(&r, path); err != nil {
			return Definition{}, err
		}

		if err := validateResource(&r, path, resolved.Auth, bindings); err != nil {
			return Definition{}, err
		}

		resolved.Resources[name] = r
	}

	for _, name := range ordered(resolved.HarnessProfiles) {
		if !validName(name) {
			return Definition{}, invalid("$.harness_profiles", "invalid harness profile name")
		}

		if err := validateHarness(resolved.HarnessProfiles[name], resolved.Resources, "$.harness_profiles."+name); err != nil {
			return Definition{}, err
		}
	}

	return resolved, nil
}

func expand(r *Resource, path string) error {
	if r.Use != "" {
		auth := PresetAuth(r.Use)
		if auth == nil {
			return invalid(path+".use", "unknown built-in preset")
		}

		adapter := strings.TrimPrefix(r.Use, "alloy.")
		if (r.Kind != "" && r.Kind != "provider") || (r.Adapter != "" && r.Adapter != adapter) {
			return invalid(path, "preset kind and adapter cannot be changed")
		}

		r.Kind, r.Adapter = "provider", adapter
		if r.Auth == nil {
			r.Auth = auth
		}

		r.Use = ""
	}

	if r.Kind == "provider" && r.Adapter != "" {
		preset, known := presets.Lookup(r.Adapter)
		if !known {
			return invalid(path+".adapter", "unsupported provider adapter")
		}

		if r.Endpoint != "" && r.Endpoint != preset.Endpoint {
			return invalid(path+".endpoint", "built-in provider endpoint cannot be changed")
		}

		r.Endpoint = preset.Endpoint
	}

	if r.Kind == "mcp" && r.Auth == nil {
		// A distinct mode, not NoAuth: composition must preserve MCP challenge
		// handling and must not claim credential availability without evidence.
		r.Auth = &Auth{Mode: "mcp_native"}
	}

	return nil
}

func validateResource(r *Resource, path string, profiles map[string]Auth, bindings map[string]string) error {
	if r.Kind != "http" && r.Kind != "provider" && r.Kind != "mcp" {
		return invalid(path+".kind", "unsupported resource kind")
	}

	if r.Kind != "provider" && r.Adapter != "" {
		return invalid(path+".adapter", "only provider resources select an adapter")
	}

	if !validEndpoint(r.Endpoint) {
		return invalid(path+".endpoint", "expected HTTPS or literal-loopback HTTP endpoint without authority or query ambiguity")
	}

	if r.Limits != nil && (r.Limits.MaxConcurrentRequests < 0 || r.Limits.MaxConcurrentRequests > gateway.MaxConcurrentRequests) {
		return invalid(path+".limits.max_concurrent_requests", "expected an integer from 0 to "+strconv.Itoa(gateway.MaxConcurrentRequests))
	}

	if r.Limits != nil && (r.Limits.TimeoutSeconds < 0 || r.Limits.TimeoutSeconds > math.MaxInt64/int64(time.Second) || r.Limits.MaxRequestBytes < 0 || r.Limits.MaxRequestBytes == math.MaxInt64) {
		return invalid(path+".limits", "limits must be nonnegative and fit runtime bounds")
	}

	if r.Auth == nil {
		return invalid(path+".auth", "explicit authentication or mode none is required")
	}

	auth := r.Auth
	if err := normalizeAuth(auth, path+".auth"); err != nil {
		return err
	}

	profile := auth.Profile
	if profile != "" {
		declaration, exists := profiles[profile]
		if !exists {
			return invalid(path+".auth.profile", "unresolved auth profile")
		}

		if auth.Apply != nil {
			if declaration.Driver != "api_key" || (declaration.Apply != nil && !strings.EqualFold(declaration.Apply.Name, auth.Apply.Name)) {
				return invalid(path+".auth.apply", "incompatible shared authentication application")
			}

			declaration.Apply = auth.Apply
		}

		auth = &declaration
	}

	if auth.Mode == "mcp_native" && r.Kind != "mcp" {
		return invalid(path+".auth", "native MCP negotiation requires an MCP resource")
	}

	if auth.Driver == "mcp_oauth" && r.Kind != "mcp" {
		return invalid(path+".auth", "MCP OAuth requires an MCP resource")
	}

	if auth.Driver == presets.OpenAISIWCDriver && (r.Kind != "provider" || r.Adapter != presets.OpenAI || r.Endpoint != presets.OpenAIEndpoint) {
		return invalid(path+".auth", "Sign in with ChatGPT requires the OpenAI preset")
	}

	if r.Kind == "mcp" && auth.Driver != "" && auth.Driver != "api_key" && auth.Driver != "mcp_oauth" {
		return invalid(path+".auth", "unsupported MCP authentication driver")
	}

	if auth.Driver == "api_key" {
		header := ""

		if preset, known := presets.Lookup(r.Adapter); known {
			header = preset.APIKeyHeader
		}

		if auth.Apply == nil {
			if header == "" {
				return invalid(path+".auth.apply", "API-key authentication requires an explicit header")
			}

			auth.Apply = &Application{Type: "header", Name: header}
		} else if header != "" && !strings.EqualFold(header, auth.Apply.Name) {
			return invalid(path+".auth.apply", "header is not supported by this provider adapter")
		}

		if r.Kind == "mcp" && mcpheaders.ValidateCredentialHeader(auth.Apply.Name) != nil {
			return invalid(path+".auth.apply", "API key cannot use an MCP protocol header")
		}
	}

	if auth.Driver == "mcp_oauth" {
		if auth.ResourceMetadataURL != "" && !sameOrigin(auth.ResourceMetadataURL, r.Endpoint) {
			return invalid(path+".auth.resource_metadata_url", "metadata must use the resource origin")
		}

		issuer := r.Endpoint
		if auth.Issuer != "" {
			issuer = auth.Issuer
			if strings.HasPrefix(r.Endpoint, "https:") && !strings.HasPrefix(issuer, "https:") {
				return invalid(path+".auth.issuer", "HTTPS resources require HTTPS issuers")
			}
		}

		if auth.IntrospectionURL != "" && !sameOrigin(auth.IntrospectionURL, issuer) {
			return invalid(path+".auth.introspection_url", "introspection must use the approved issuer origin")
		}
	}

	if r.Kind == "mcp" && (r.Request != nil || r.Verify != nil) {
		return invalid(path, "MCP uses its own request and verification policy")
	}

	credentialHeader := ""
	if auth.Driver == "api_key" && auth.Apply != nil {
		credentialHeader = auth.Apply.Name
	}

	if auth.Driver == "oauth" || auth.Driver == presets.OpenAISIWCDriver {
		credentialHeader = "Authorization"
	}

	if r.Request != nil {
		policy, err := upstream.CompilePolicy(*r.Request, credentialHeader)
		if err != nil {
			return invalid(path+".request", "invalid or authority-related request policy")
		}

		r.Request = &policy
	}

	verification, err := upstream.CompileVerification(r.Verify)
	if err != nil {
		return invalid(path+".verify", "invalid verification operation")
	}

	r.Verify = verification

	if profile != "" {
		binding := *auth
		binding.Setup = nil // Setup guidance does not confer authority.

		target := r.Endpoint
		if auth.Driver == "api_key" {
			u, _ := url.Parse(target)
			target = upstream.Origin(u)
		}

		encoded, _ := json.Marshal(binding)

		key := target + "\n" + string(encoded)
		if prior, exists := bindings[profile]; exists && prior != key {
			return invalid(path+".auth.profile", "shared profile has incompatible endpoint or application")
		}

		bindings[profile] = key
	}

	return nil
}

func validEndpoint(value string) bool {
	u, err := upstream.URL(value)
	if err != nil || strings.Contains(value, "#") || strings.HasSuffix(u.Host, ":") || u.RawPath != "" || !upstream.SafePath(u.Path) {
		return false
	}

	if u.Port() != "" {
		port, err := strconv.Atoi(u.Port())
		return err == nil && port > 0 && port <= 65535
	}

	return true
}

func sameOrigin(a, b string) bool {
	left, leftErr := upstream.URL(a)
	right, rightErr := upstream.URL(b)

	return leftErr == nil && rightErr == nil && upstream.Origin(left) == upstream.Origin(right)
}

func validRedirect(value string) bool {
	if strings.Contains(value, "#") {
		return false
	}

	u, err := url.Parse(value)
	if err != nil {
		return false
	}

	port, _ := strconv.Atoi(u.Port())
	ip := net.ParseIP(u.Hostname())

	return u.Scheme == "http" && ip != nil && ip.IsLoopback() && port > 0 && port <= 65535 &&
		u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && u.RawPath == "" &&
		u.Path != "" && upstream.SafePath(u.Path)
}

func validateHarness(h Harness, resources map[string]Resource, path string) error {
	if (h.Codex == nil) == (h.OpenCode == nil) {
		return invalid(path, "select exactly one native harness option object")
	}

	if resource, exists := resources[h.Provider]; !exists || resource.Kind != "provider" {
		return invalid(path+".provider", "expected a registered provider resource")
	}

	seen := make(map[string]bool)

	for _, name := range h.MCP {
		resource, exists := resources[name]
		if !exists || resource.Kind != "mcp" || seen[name] || (h.Codex != nil && strings.Contains(name, ".")) {
			return invalid(path+".mcp", "invalid, duplicate, or incompatible MCP reference")
		}

		seen[name] = true
	}

	if h.OpenCode != nil && (strings.TrimSpace(h.OpenCode.Model) == "" || strings.TrimSpace(h.OpenCode.Model) != h.OpenCode.Model || !slices.Contains([]string{"openai-responses", "openai-chat-completions"}, h.OpenCode.API)) {
		return invalid(path+".opencode", "expected model and supported native provider API")
	}

	return nil
}
