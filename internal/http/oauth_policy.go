package http

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

const defaultOAuthMaxLifetime = 366 * 24 * time.Hour

// OAuthPolicy enables optional generic OAuth capabilities beyond a static
// registered public client. It contains configuration, never credential state.
type OAuthPolicy struct {
	// Method optionally names a policy for setup/status inspection. The
	// declaration still authenticates as OAuth; empty reports "oauth".
	Method string
	// Dynamic enables an ephemeral loopback callback and captures the public
	// client identifier issued during authorization.
	Dynamic *OAuthDynamicClient
	// Identity persists a host identifier and verifies signed ID tokens against
	// JWKS, binding reauthorization to the same registered account.
	Identity *OAuthIdentity
	// RequiredScopes are granted scopes required for bearer authority. A login
	// without them may persist identity registration but cannot issue bearers.
	RequiredScopes []string
	// Token bounds token lifetime and refresh behavior.
	Token OAuthTokenPolicy
	// AllowedRequests restricts which exact requests may receive credentials.
	// Empty permits any authenticated request to the configured resource.
	AllowedRequests []OAuthRequest
	// RetainRegistration makes Logout clear tokens, scope, and ID token while
	// preserving host/client/subject registration metadata for future sign-in.
	RetainRegistration bool
}

// OAuthDynamicClient configures server-issued public client registration over
// an ephemeral literal-loopback callback.
type OAuthDynamicClient struct {
	// CallbackPath is the exact loopback callback path.
	CallbackPath string
	// InitialClientID is used until the authorization server issues a client.
	InitialClientID string
	// AgentHintParam/AgentHint add a first-registration-only authorization hint.
	// The parameter must be an extension name distinct from HostIDParam.
	AgentHintParam string
	AgentHint      string
}

// OAuthIdentity binds sign-in to a persisted host ID and signed identity.
type OAuthIdentity struct {
	// JWKSURL supplies the public signing keys for ID-token verification.
	JWKSURL string
	// HostIDParam carries the persisted host ID on authorization requests.
	// It must be an extension parameter name.
	HostIDParam string
}

// OAuthTokenPolicy bounds issued and refreshed token authority.
type OAuthTokenPolicy struct {
	// MaxLifetime bounds issued and refreshed token lifetimes. Zero selects the
	// default 366 days supported by the shared engine.
	MaxLifetime time.Duration
	// RequireExpiry rejects saved or returned tokens without a server expiry.
	RequireExpiry bool
	// RequireRefreshToken requires a valid refresh token whenever bearer
	// authority is accepted or saved.
	RequireRefreshToken bool
	// RequireRotation requires refresh responses to issue a different, valid
	// refresh token.
	RequireRotation bool
	// RequireScopeResponse requires login token responses to assert granted
	// scopes.
	RequireScopeResponse bool
}

// OAuthRequest names one exact HTTP operation permitted to receive credentials.
type OAuthRequest struct {
	Method string
	Path   string
}

func validateOAuthPolicy(config OAuthProfileConfig) error {
	policy := config.Policy
	if policy == nil {
		return nil
	}

	if policy.Method != "" && ValidateToken(policy.Method) != nil {
		return errors.New("invalid OAuth policy method")
	}

	if policy.Dynamic != nil {
		dynamic := policy.Dynamic

		if config.ClientID != "" || config.RedirectURL != "" {
			return errors.New("dynamic OAuth client cannot also declare a static client or redirect")
		}

		if dynamic.InitialClientID == "" || ValidateToken(dynamic.InitialClientID) != nil {
			return errors.New("dynamic OAuth requires a valid initial public client ID")
		}

		_, err := url.ParseRequestURI(dynamic.CallbackPath)
		if err != nil || !strings.HasPrefix(dynamic.CallbackPath, "/") ||
			strings.ContainsAny(dynamic.CallbackPath, "?#") || !SafePath(dynamic.CallbackPath) {
			return errors.New("dynamic OAuth requires a safe loopback callback path")
		}

		if (dynamic.AgentHintParam == "") != (dynamic.AgentHint == "") {
			return errors.New("dynamic OAuth agent hint requires both parameter and value")
		}

		if dynamic.AgentHintParam != "" && (!validOAuthPolicyParam(dynamic.AgentHintParam) || ValidateToken(dynamic.AgentHint) != nil) {
			return errors.New("invalid dynamic OAuth agent hint")
		}
	}

	if policy.Identity != nil {
		identity := policy.Identity

		if config.Issuer == "" {
			return errors.New("OIDC identity verification requires an approved issuer")
		}

		jwks, err := URL(identity.JWKSURL)

		issuer, issuerErr := URL(config.Issuer)
		if err != nil || issuerErr != nil || Origin(jwks) != Origin(issuer) {
			return errors.New("OIDC identity verification requires a JWKS URL on the approved issuer origin")
		}

		if !validOAuthPolicyParam(identity.HostIDParam) {
			return errors.New("OIDC identity verification requires a valid host ID parameter")
		}

		if policy.Dynamic != nil && identity.HostIDParam == policy.Dynamic.AgentHintParam {
			return errors.New("OAuth host ID and agent hint parameters must differ")
		}
	}

	for _, scope := range policy.RequiredScopes {
		if scope == "" || strings.ContainsAny(scope, " \t\r\n") {
			return errors.New("invalid required OAuth scope")
		}

		if !slices.Contains(config.Scopes, scope) {
			return errors.New("required OAuth scope must also be requested")
		}
	}

	if policy.Token.MaxLifetime < 0 || (policy.Token.MaxLifetime > 0 && policy.Token.MaxLifetime < time.Second) ||
		policy.Token.MaxLifetime > defaultOAuthMaxLifetime {
		return errors.New("invalid OAuth token lifetime policy")
	}

	for _, rule := range policy.AllowedRequests {
		if rule.Method == "" || strings.ToUpper(rule.Method) != rule.Method || strings.ContainsAny(rule.Method, " \t\r\n") ||
			rule.Path == "" || rule.Path[0] != '/' || !SafePath(rule.Path) {
			return errors.New("invalid OAuth request restriction")
		}
	}

	if len(policy.AllowedRequests) > 0 && config.Resource == "" {
		return errors.New("OAuth request restrictions require a resource")
	}

	return nil
}

// Policy options can add extension parameters, but cannot replace values
// controlled by the authorization code flow or standard OAuth/OIDC parameters.
func validOAuthPolicyParam(name string) bool {
	switch name {
	case "client_id", "redirect_uri", "response_type", "scope", "state",
		"code_challenge", "code_challenge_method", "resource", "nonce", "id_token_hint",
		"response_mode", "request", "request_uri", "prompt", "max_age", "login_hint",
		"display", "ui_locales", "claims_locales", "acr_values", "claims",
		"authorization_details", "dpop_jkt":
		return false
	}

	return ValidateToken(name) == nil
}

// CloneOAuthPolicy copies mutable policy configuration.
func CloneOAuthPolicy(policy *OAuthPolicy) *OAuthPolicy {
	if policy == nil {
		return nil
	}

	copy := *policy
	if policy.Dynamic != nil {
		dynamic := *policy.Dynamic
		copy.Dynamic = &dynamic
	}

	if policy.Identity != nil {
		identity := *policy.Identity
		copy.Identity = &identity
	}

	copy.RequiredScopes = append([]string(nil), policy.RequiredScopes...)
	copy.AllowedRequests = append([]OAuthRequest(nil), policy.AllowedRequests...)

	return &copy
}

func (p *OAuthProfile) policy() *OAuthPolicy {
	if p.config.Policy == nil {
		return nil
	}

	return p.config.Policy
}

func (p *OAuthProfile) dynamic() *OAuthDynamicClient {
	if policy := p.policy(); policy != nil {
		return policy.Dynamic
	}

	return nil
}

func (p *OAuthProfile) identity() *OAuthIdentity {
	if policy := p.policy(); policy != nil {
		return policy.Identity
	}

	return nil
}

func (p *OAuthProfile) requiredScopes() []string {
	if policy := p.policy(); policy != nil {
		return policy.RequiredScopes
	}

	return nil
}

func (p *OAuthProfile) tokenPolicy() OAuthTokenPolicy {
	if policy := p.policy(); policy != nil {
		return policy.Token
	}

	return OAuthTokenPolicy{}
}

func (p *OAuthProfile) hasRequiredScopes(scope string) bool {
	required := p.requiredScopes()

	return len(required) == 0 || includesScopes(scope, required)
}

func (p *OAuthProfile) maxLifetime() time.Duration {
	if lifetime := p.tokenPolicy().MaxLifetime; lifetime > 0 {
		return lifetime
	}

	return defaultOAuthMaxLifetime
}

func (p *OAuthProfile) validToken(token *oauth2.Token) bool {
	if token == nil || !strings.EqualFold(token.TokenType, "Bearer") || ValidateToken(token.AccessToken) != nil {
		return false
	}

	policy := p.tokenPolicy()
	if policy.RequireExpiry && token.Expiry.IsZero() {
		return false
	}

	if policy.RequireRefreshToken || policy.RequireRotation {
		if ValidateToken(token.RefreshToken) != nil {
			return false
		}
	}

	return true
}

func (p *OAuthProfile) RetainsRegistration() bool {
	policy := p.policy()

	return policy != nil && policy.RetainRegistration
}

func (p *OAuthProfile) issuedClient(value string) bool {
	dynamic := p.dynamic()

	return dynamic != nil && value != "" && value != dynamic.InitialClientID && ValidateToken(value) == nil
}

func (p *OAuthProfile) requestAllowed(r *http.Request) bool {
	policy := p.policy()
	if policy == nil || len(policy.AllowedRequests) == 0 {
		return true
	}

	if r == nil || r.URL == nil || r.URL.User != nil || r.URL.Opaque != "" || r.URL.RawPath != "" || (r.Host != "" && r.Host != r.URL.Host) {
		return false
	}

	resource, err := URL(p.config.Resource)
	if err != nil || r.URL.Scheme != resource.Scheme || r.URL.Host != resource.Host {
		return false
	}

	for _, rule := range policy.AllowedRequests {
		if r.Method == rule.Method && r.URL.Path == rule.Path {
			return true
		}
	}

	return false
}
