package serverdefinition

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	upstream "alloy/internal/http"
	"alloy/internal/provider/presets"
)

// authFields also checks explicitly supplied empty fields during decoding.
// Using one allowlist keeps programmatic and JSON variant checks aligned.
func authFields(auth Auth) []string {
	switch {
	case auth.Profile != "":
		return []string{"profile", "apply"}
	case auth.Mode != "":
		return []string{"mode"}
	}

	switch auth.Driver {
	case "api_key":
		return []string{"driver", "source", "apply", "setup"}
	case "oauth":
		return []string{"driver", "source", "issuer", "authorization_url", "token_url", "client_id", "redirect_url", "scopes", "resource"}
	case presets.OpenAISIWCDriver:
		return []string{"driver", "source"}
	case "mcp_oauth":
		return []string{"driver", "source", "issuer", "resource_metadata_url", "client_id", "redirect_url", "scopes", "introspection_url", "identity_fields"}
	default:
		return nil
	}
}

func checkAuthFields(auth Auth, fields map[string]any, path string) error {
	if auth.Driver == "openai" {
		return invalid(path, "select api_key or openai_siwc for the OpenAI preset")
	}

	allowed := authFields(auth)
	if allowed == nil {
		return invalid(path, "select a supported driver, profile, or mode")
	}

	for _, name := range ordered(fields) {
		if !slices.Contains(allowed, name) {
			return invalid(path, "field does not belong to this authentication variant")
		}
	}

	return nil
}

func normalizeAuth(a *Auth, path string) error {
	encoded, _ := json.Marshal(a)

	var fields map[string]any

	_ = json.Unmarshal(encoded, &fields)
	if err := checkAuthFields(*a, fields, path); err != nil {
		return err
	}

	if a.Apply != nil {
		if a.Apply.Type != "header" || upstream.ValidateCredentialHeader(a.Apply.Name) != nil {
			return invalid(path+".apply", "expected a supported credential header")
		}

		a.Apply.Name = http.CanonicalHeaderKey(a.Apply.Name)
	}

	if a.Profile != "" {
		if !validName(a.Profile) {
			return invalid(path+".profile", "invalid profile reference")
		}

		return nil
	}

	if a.Mode != "" {
		if a.Mode != "none" && a.Mode != "mcp_native" {
			return invalid(path+".mode", "unsupported authentication mode")
		}

		return nil
	}

	if a.Source == nil {
		a.Source = &Source{Type: "managed"}
	}

	if (a.Source.Type != "managed" || a.Source.Env != "") && (a.Source.Type != "environment" || !environmentPattern.MatchString(a.Source.Env)) {
		return invalid(path+".source", "expected managed storage or an explicit environment reference")
	}

	if a.Driver != "api_key" && a.Source.Type != "managed" {
		return invalid(path+".source", "this authentication driver requires managed storage")
	}

	if a.Setup != nil && !validEndpoint(a.Setup.URL) {
		return invalid(path+".setup.url", "invalid setup URL")
	}

	for _, scope := range a.Scopes {
		if scope == "" || strings.ContainsAny(scope, " \t\r\n") {
			return invalid(path+".scopes", "scopes must be nonempty without whitespace")
		}
	}

	for _, field := range a.IdentityFields {
		if !validName(field) {
			return invalid(path+".identity_fields", "invalid identity field name")
		}
	}

	for _, endpoint := range []struct{ name, value string }{
		{"issuer", a.Issuer}, {"authorization_url", a.AuthorizationURL}, {"token_url", a.TokenURL},
		{"resource", a.Resource}, {"resource_metadata_url", a.ResourceMetadataURL}, {"introspection_url", a.IntrospectionURL},
	} {
		if endpoint.value != "" && !validEndpoint(endpoint.value) {
			return invalid(path+"."+endpoint.name, "invalid authentication endpoint")
		}
	}

	if a.Driver == "oauth" {
		if a.ClientID == "" || !validRedirect(a.RedirectURL) {
			return invalid(path, "OAuth requires a registered public client and fixed literal-loopback redirect")
		}

		if (a.AuthorizationURL == "") != (a.TokenURL == "") || (a.Issuer == "" && a.TokenURL == "") {
			return invalid(path, "OAuth requires an approved issuer or both explicit authorization and token endpoints")
		}

		if a.Issuer != "" && a.TokenURL != "" && (!sameOrigin(a.Issuer, a.AuthorizationURL) || !sameOrigin(a.Issuer, a.TokenURL)) {
			return invalid(path, "explicit OAuth endpoints must use the approved issuer origin")
		}
	}

	if a.Driver == "mcp_oauth" && (a.ClientID != "" || a.RedirectURL != "") && (a.ClientID == "" || !validMCPRedirect(a.RedirectURL)) {
		return invalid(path, "registered MCP OAuth clients require client_id and http://127.0.0.1:<port>/oauth/callback")
	}

	return nil
}

func validMCPRedirect(value string) bool {
	if !validRedirect(value) {
		return false
	}

	u, _ := url.Parse(value)
	port, _ := strconv.Atoi(u.Port())

	return u.Host == "127.0.0.1:"+strconv.Itoa(port) && u.Path == "/oauth/callback"
}

// PresetAuth supplies the implicit auth declaration used by a resource preset
// and by CLI authoring when an operator overrides only its source or guidance.
func PresetAuth(use string) *Auth {
	adapter, ok := strings.CutPrefix(use, "alloy.")
	if _, known := presets.Lookup(adapter); ok && known {
		return &Auth{Driver: "api_key"}
	}

	return nil
}
