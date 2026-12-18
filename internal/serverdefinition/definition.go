// Package serverdefinition decodes and validates CLI-owned server definitions.
// It describes configuration only: no credentials, network calls, or runtime
// objects are created while loading a definition.
package serverdefinition

import (
	upstream "alloy/internal/http"
	"encoding/json"
)

const Version = 1

const MaxBytes = 1 << 20

// Definition is the authored form. Resolve returns an independent, validated
// copy with built-in presets and authentication defaults expanded.
type Definition struct {
	SchemaVersion   int                 `json:"schema_version"`
	Name            string              `json:"name"`
	Access          Access              `json:"access"`
	Auth            map[string]Auth     `json:"auth,omitempty"`
	Resources       map[string]Resource `json:"resources"`
	HarnessProfiles map[string]Harness  `json:"harness_profiles,omitempty"`
}

type Access struct {
	Mode string `json:"mode"`
}

type Resource struct {
	Use      string                  `json:"use,omitempty"`
	Kind     string                  `json:"kind,omitempty"`
	Adapter  string                  `json:"adapter,omitempty"`
	Endpoint string                  `json:"endpoint,omitempty"`
	Auth     *Auth                   `json:"auth,omitempty"`
	Limits   *Limits                 `json:"limits,omitempty"`
	Request  *upstream.RequestPolicy `json:"request,omitempty"`
	Verify   *upstream.Verification  `json:"verify,omitempty"`
}

type Limits struct {
	MaxConcurrentRequests int   `json:"max_concurrent_requests,omitempty"`
	TimeoutSeconds        int64 `json:"timeout_seconds,omitempty"`
	MaxRequestBytes       int64 `json:"max_request_bytes,omitempty"`
}

// Auth is a tagged declaration. Profile, mode, and driver are mutually
// exclusive. The validator rejects fields that do not belong to the variant.
type Auth struct {
	Profile             string       `json:"profile,omitempty"`
	Mode                string       `json:"mode,omitempty"`
	Driver              string       `json:"driver,omitempty"`
	Source              *Source      `json:"source,omitempty"`
	Apply               *Application `json:"apply,omitempty"`
	Setup               *Setup       `json:"setup,omitempty"`
	Issuer              string       `json:"issuer,omitempty"`
	AuthorizationURL    string       `json:"authorization_url,omitempty"`
	TokenURL            string       `json:"token_url,omitempty"`
	ClientID            string       `json:"client_id,omitempty"`
	RedirectURL         string       `json:"redirect_url,omitempty"`
	Scopes              []string     `json:"scopes,omitempty"`
	Resource            string       `json:"resource,omitempty"`
	ResourceMetadataURL string       `json:"resource_metadata_url,omitempty"`
	IntrospectionURL    string       `json:"introspection_url,omitempty"`
	IdentityFields      []string     `json:"identity_fields,omitempty"`
}

type Source struct {
	Type string `json:"type"`
	Env  string `json:"env,omitempty"`
}

type Application struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

type Setup struct {
	URL string `json:"url"`
}

// Harness mirrors only currently supported native options. It does not run a
// harness or grant access to its dependencies.
type Harness struct {
	Provider string           `json:"provider"`
	MCP      []string         `json:"mcp,omitempty"`
	Codex    *CodexOptions    `json:"codex,omitempty"`
	OpenCode *OpenCodeOptions `json:"opencode,omitempty"`
}

type CodexOptions struct {
	Model          string `json:"model,omitempty"`
	SandboxMode    string `json:"sandboxMode,omitempty"`
	ApprovalPolicy string `json:"approvalPolicy,omitempty"`
	WebSearchMode  string `json:"webSearchMode,omitempty"`
	DisableShell   bool   `json:"disableShell,omitempty"`
}

type OpenCodeOptions struct {
	Model string `json:"model"`
	API   string `json:"api"`
}

// clone avoids sharing mutable maps, slices, or pointers with the caller.
func clone(d Definition) Definition {
	data, _ := json.Marshal(d)

	var copy Definition

	_ = json.Unmarshal(data, &copy)

	return copy
}
