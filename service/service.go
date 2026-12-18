// Package service declares HTTP connections and upstream authentication.
// Declarations contain configuration, never credentials or running clients.
package service

import (
	"context"
	"net/http"
	"time"

	"alloy/credentials"
	upstream "alloy/internal/http"
)

// HTTP declares one fixed upstream. Registration never grants node access.
type HTTP struct {
	BaseURL         string
	Auth            Auth
	Request         RequestPolicy
	Verify          *Verification
	Timeout         time.Duration
	MaxRequestBytes int64
	// MaxConcurrentRequests includes streams. Zero selects 32; maximum 1024. Excess gets 503.
	MaxConcurrentRequests int
}

// RequestPolicy bounds nonsecret request configuration. It cannot change the
// destination or set credentials; upstream authentication runs afterward.
type RequestPolicy = upstream.RequestPolicy

// Verification selects a safe read operation beneath the registered base URL.
// Success proves access only to this operation at the recorded time.
type Verification = upstream.Verification

type VerificationResult struct {
	State      string    `json:"state"`
	CheckedAt  time.Time `json:"checked_at,omitzero"`
	Method     string    `json:"method,omitempty"`
	Path       string    `json:"path,omitempty"`
	StatusCode int       `json:"status_code,omitempty"`
}

// Auth is an inline declaration or an explicit reference to a named profile.
type Auth interface{ AuthMethod() string }

// Source selects one source; there is no implicit fallback between sources.
type Source struct {
	Type string `json:"type"`
	Env  string `json:"env,omitempty"`
}

func Managed() Source                { return Source{Type: "managed"} }
func Environment(name string) Source { return Source{Type: "environment", Env: name} }

// APIKey describes a key, not its value. Header is required for generic HTTP;
// known adapters supply their supported default (Authorization means Bearer).
type APIKey struct {
	Header   string
	Source   Source
	SetupURL string
}

func (APIKey) AuthMethod() string { return "api_key" }

// OAuth supports authorization code with S256 PKCE and public clients.
// Supply an approved Issuer for discovery, or both explicit endpoints. A
// Policy optionally adds server-issued client registration, identity binding,
// token restrictions, request restrictions, and registration-retaining logout.
// Device flow, client credentials, and confidential clients are not supported.
type OAuth struct {
	Source           Source
	Issuer           string
	AuthorizationURL string
	TokenURL         string
	ClientID         string
	RedirectURL      string
	Scopes           []string
	Resource         string
	Policy           *OAuthPolicy
}

// OAuthPolicy exposes optional shared OAuth engine capabilities without
// vendor-specific mechanics in the engine.
type (
	OAuthPolicy        = upstream.OAuthPolicy
	OAuthDynamicClient = upstream.OAuthDynamicClient
	OAuthIdentity      = upstream.OAuthIdentity
	OAuthTokenPolicy   = upstream.OAuthTokenPolicy
	OAuthRequest       = upstream.OAuthRequest
)

func (OAuth) AuthMethod() string { return "oauth" }

// NoAuth explicitly opts into an unauthenticated upstream, not public Alloy access.
type NoAuth struct{}

func (NoAuth) AuthMethod() string { return "none" }

// Reference shares setup and renewal with a previously declared named profile.
// Apply optionally supplies the resource's application of a shared API key.
type Reference struct {
	Profile string
	Apply   []Application
}

func (Reference) AuthMethod() string { return "reference" }

type Application struct{ Header string }

func Header(name string) Application { return Application{Header: name} }
func Bearer() Application            { return Header("Authorization") }
func Use(profile string, application ...Application) Reference {
	return Reference{Profile: profile, Apply: append([]Application(nil), application...)}
}

// Custom selects a trusted Go driver supplied separately to the server.
// It is a dependency reference, not executable code or an extension protocol.
type Custom struct{ Driver string }

func (Custom) AuthMethod() string { return "custom" }

// Policy describes a protocol adapter's supported methods and API-key defaults.
// Empty Methods permits all built-in methods; it does not assert upstream support.
type Policy struct {
	Methods      []string
	APIKeyHeader string
	SetupURL     string
	// Account is an adapter's explicit storage slot, not a verified identity.
	Account string
}

type Setup struct {
	Method      string
	URL         string
	Environment string
}

type Status struct {
	State        string // ready, renewal_required, setup_required, unavailable, not_required, or unknown (MCP-native before negotiation)
	Setup        Setup
	Verification *VerificationResult `json:",omitempty"`
}

// LoginOptions applies only to explicit setup. Secret is obtained through a
// protected input callback, never a command-line argument. Replace is explicit.
type LoginOptions struct {
	Replace     bool
	ReadSecret  func(context.Context) (string, error)
	OpenBrowser func(context.Context, string) error
}

// Driver and its optional capabilities must support concurrent calls, honor
// cancellation and keep errors free of secrets. Only Login may prompt. Inspect
// must not renew or contact upstreams. Authenticate may coordinate renewal.
//
// Authenticate runs after routing and policy, including on verification probes.
// Body and GetBody provide independent readers over the bounded upload (also
// when empty). Do not retain the request. Apply credential headers and, for
// HTTP/providers only, query signatures. Preserve method, destination, framing,
// cancellation and protocol fields. Failure prevents transport.
type Driver interface {
	Inspect(context.Context) (Status, error)
	Login(context.Context, LoginOptions) error
	Authenticate(*http.Request) error
}

// LogoutDriver overrides managed record deletion during explicit logout.
// An error fails logout without falling back to deletion.
type LogoutDriver interface {
	Logout(context.Context) error
}

// BearerCredentialSource returns the complete current Authorization value
// (including "Bearer ") without prompting, renewing or contacting upstreams.
// Missing or failed comparisons leave cached HTTP/provider evidence stale.
type BearerCredentialSource interface {
	CurrentBearerCredential(context.Context) (string, error)
}

// ResponseObserver receives the final MCP status and a private copy of
// WWW-Authenticate values before filtering or session commitment. Treat them
// as sensitive. An error rejects the exchange with a generic 502, without retry.
type ResponseObserver interface {
	ObserveResponse(ctx context.Context, status int, challenges []string) error
}

type DriverConfig struct {
	Endpoint string
	// Store is optional for drivers owning an external source/lifecycle. WithName
	// or an injected store supplies a configuration-bound managed record.
	Store credentials.Store
}

type DriverFactory func(DriverConfig) (Driver, error)
