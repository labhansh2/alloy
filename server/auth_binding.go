package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	upstream "alloy/internal/http"
	mcpheaders "alloy/internal/mcp"
	"alloy/internal/nodesession"
	"alloy/mcp"
	"alloy/service"
)

func cloneAuth(auth service.Auth) (service.Auth, error) {
	switch a := auth.(type) {
	case service.APIKey:
		if a.Source == (service.Source{}) {
			a.Source = service.Managed()
		}

		if err := validateSource(a.Source); err != nil {
			return nil, err
		}

		if a.Header != "" {
			if err := upstream.ValidateCredentialHeader(a.Header); err != nil {
				return nil, err
			}
		}

		if a.SetupURL != "" {
			if _, err := upstream.URL(a.SetupURL); err != nil {
				return nil, errors.New("invalid setup URL")
			}
		}

		return a, nil
	case service.OAuth:
		if a.Source == (service.Source{}) {
			a.Source = service.Managed()
		}

		if a.Source.Type != "managed" || a.Source.Env != "" {
			return nil, errors.New("OAuth requires a managed credential source")
		}

		a.Scopes = slices.Clone(a.Scopes)
		a.Policy = upstream.CloneOAuthPolicy(a.Policy)

		return a, nil
	case service.NoAuth:
		return a, nil
	case mcp.NativeAuthorization:
		return a, nil
	case service.Reference:
		if err := nodesession.ValidateName(a.Profile); err != nil {
			return nil, errors.New("invalid auth reference")
		}

		if len(a.Apply) > 1 {
			return nil, errors.New("select at most one authentication application")
		}

		a.Apply = slices.Clone(a.Apply)

		return a, nil
	case service.Custom:
		if err := nodesession.ValidateName(a.Driver); err != nil {
			return nil, errors.New("invalid auth driver reference")
		}

		return a, nil
	case mcp.Authorization:
		a.Scopes = slices.Clone(a.Scopes)
		a.IdentityFields = slices.Clone(a.IdentityFields)

		return a, nil
	default:
		return nil, errors.New("explicit supported authentication is required; use service.NoAuth for public upstreams")
	}
}

var environmentName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validateSource(source service.Source) error {
	switch source.Type {
	case "managed":
		if source.Env == "" {
			return nil
		}
	case "environment":
		if environmentName.MatchString(source.Env) {
			return nil
		}
	}

	return errors.New("invalid credential source")
}

type resolvedAuth struct {
	id          string
	declaration service.Auth
	binding     string
}

// resolveAuthLocked validates each consumer, even when the profile is already bound.
func (s *Server) resolveAuthLocked(resource, endpoint string, auth service.Auth, policy service.Policy) (resolvedAuth, error) {
	id := resource

	if policy.Account != "" {
		if err := nodesession.ValidateName(policy.Account); err != nil || policy.Account == "." || policy.Account == ".." {
			return resolvedAuth{}, errors.New("invalid authentication account slot")
		}
	}

	if ref, ok := auth.(service.Reference); ok {
		if len(ref.Apply) > 1 {
			return resolvedAuth{}, errors.New("select at most one authentication application")
		}

		declaration := s.authProfiles[ref.Profile]
		if declaration == nil {
			return resolvedAuth{}, errors.New("unknown auth profile")
		}

		id = ref.Profile
		auth = declaration

		if len(ref.Apply) == 1 {
			header := ref.Apply[0].Header

			key, ok := auth.(service.APIKey)
			if header == "" || !ok || (key.Header != "" && !strings.EqualFold(key.Header, header)) {
				return resolvedAuth{}, errors.New("incompatible auth application")
			}

			key.Header = header
			auth = key
		}
	}

	declaration, err := cloneAuth(auth)
	if err != nil {
		return resolvedAuth{}, err
	}

	method := declaration.AuthMethod()
	if len(policy.Methods) > 0 && !slices.Contains(policy.Methods, method) {
		return resolvedAuth{}, errors.New("authentication method is not supported by this adapter")
	}

	// Validate the consuming protocol on every binding, including a reference
	// to a profile whose runtime has already been constructed by another kind.
	switch method {
	case "mcp_oauth", "mcp_native":
		if !strings.HasPrefix(resource, "mcp/") {
			return resolvedAuth{}, errors.New("MCP authorization may only authenticate an MCP resource")
		}
	case "oauth":
		if strings.HasPrefix(resource, "mcp/") {
			return resolvedAuth{}, errors.New("MCP requires mcp.Authorization, not generic OAuth")
		}
	}

	u, err := upstream.URL(endpoint)
	if err != nil || !upstream.SafePath(u.Path) {
		return resolvedAuth{}, errors.New("invalid service endpoint")
	}

	if key, ok := declaration.(service.APIKey); ok {
		declaration, err = resolveKeyApplication(key, policy, strings.HasPrefix(resource, "mcp/"))
		if err != nil {
			return resolvedAuth{}, err
		}
	}

	binding, err := authBinding(id, s.authNamespace, endpoint, upstream.Origin(u), policy.Account, declaration)

	return resolvedAuth{id: id, declaration: declaration, binding: binding}, err
}

func resolveKeyApplication(key service.APIKey, policy service.Policy, isMCP bool) (service.Auth, error) {
	if key.Header != "" && policy.APIKeyHeader != "" && !strings.EqualFold(key.Header, policy.APIKeyHeader) {
		return nil, errors.New("API-key application is not supported by this adapter")
	}

	if key.Header == "" {
		key.Header = policy.APIKeyHeader
	}

	key.Header = http.CanonicalHeaderKey(key.Header)
	if key.Header == "" {
		return nil, errors.New("generic API-key authentication requires an explicit header")
	}

	if isMCP {
		if err := mcpheaders.ValidateCredentialHeader(key.Header); err != nil {
			return nil, err
		}
	}

	if key.SetupURL == "" {
		key.SetupURL = policy.SetupURL
	}

	// Validate adapter defaults under the same rules as explicit settings.
	return cloneAuth(key)
}

// The serialized field order, marker and normalized declaration are persistent.
func authBinding(id, namespace, endpoint, origin, account string, declaration service.Auth) (string, error) {
	method := declaration.AuthMethod()
	// Named sharing is intentionally conservative: API keys may share only the
	// same origin/application. Resource-bound OAuth/MCP/custom drivers also bind
	// the exact endpoint. No credential sharing is inferred across audiences.
	target := origin
	if method != "api_key" && method != "none" {
		target = endpoint
	}

	boundDeclaration := declaration
	if key, ok := declaration.(service.APIKey); ok {
		// Setup guidance is not authority: fixing a documentation URL must not
		// invalidate the credential or prevent otherwise compatible sharing.
		key.SetupURL = ""
		boundDeclaration = key
	}
	// New marker-only declarations would otherwise encode like NoAuth ({}).
	// Preserve existing non-marker binding encodings for Go SDK consumers.
	bindingMethod := ""
	if method == "mcp_native" {
		bindingMethod = method
	}

	encoded, err := json.Marshal(struct {
		ID          string
		Namespace   string
		Target      string
		Account     string
		Method      string `json:",omitempty"`
		Declaration service.Auth
	}{id, namespace, target, account, bindingMethod, boundDeclaration})
	if err != nil {
		return "", errors.New("cannot encode authentication binding")
	}

	digest := sha256.Sum256(encoded)

	return hex.EncodeToString(digest[:]), nil
}
