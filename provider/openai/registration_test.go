package openai_test

import (
	"slices"
	"testing"
	"time"

	"alloy/provider/openai"
	"alloy/server"
	"alloy/service"
)

func TestConfigureOpenAIWithExplicitEnvironment(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")

	srv := server.New()
	if err := srv.AddProvider("openai", openai.Provider(openai.WithAuth(service.APIKey{
		Source: service.Environment("OPENAI_API_KEY"),
	}))); err != nil {
		t.Fatal(err)
	}

	status, err := srv.AuthStatus(t.Context(), "provider/openai")
	if err != nil || status.State != "setup_required" || status.Setup.Environment != "OPENAI_API_KEY" {
		t.Fatal(status, err)
	}

	t.Setenv("OPENAI_API_KEY", "test-upstream-key")

	if status, err := srv.AuthStatus(t.Context(), "provider/openai"); err != nil || status.State != "ready" {
		t.Fatal(status, err)
	}
}

func TestWithSIWCDeclaresSharedOAuthPolicy(t *testing.T) {
	if openai.SIWCDriver != "openai_siwc" {
		t.Fatal(openai.SIWCDriver)
	}

	auth, ok := openai.Provider(openai.WithSIWC()).Auth.(service.OAuth)
	if !ok || auth.Source.Type != "managed" || auth.Issuer != "https://auth.openai.com" ||
		auth.AuthorizationURL != "https://auth.openai.com/api/accounts/authorize" ||
		auth.TokenURL != "https://auth.openai.com/api/accounts/oauth/token" ||
		auth.ClientID != "" || auth.RedirectURL != "" || auth.Resource != "https://api.openai.com/v1" ||
		!slices.Equal(auth.Scopes, []string{"openid", "profile", "email", "offline_access", "resource.invoke", "chatgpt.tokens.use.direct"}) {
		t.Fatalf("incorrect OAuth declaration: %+v", auth)
	}

	policy := auth.Policy
	if policy == nil || policy.Method != openai.SIWCDriver || !policy.RetainRegistration ||
		policy.Dynamic == nil || policy.Dynamic.CallbackPath != "/auth/callback" || policy.Dynamic.InitialClientID != "dynamic_agent_client" ||
		policy.Dynamic.AgentHintParam != "agent_name_hint" || policy.Dynamic.AgentHint != "Alloy" ||
		policy.Identity == nil || policy.Identity.JWKSURL != "https://auth.openai.com/.well-known/jwks.json" || policy.Identity.HostIDParam != "ext_agent_host_id" ||
		!slices.Equal(policy.RequiredScopes, []string{"resource.invoke", "chatgpt.tokens.use.direct"}) ||
		policy.Token != (service.OAuthTokenPolicy{MaxLifetime: time.Hour, RequireExpiry: true, RequireRefreshToken: true, RequireRotation: true, RequireScopeResponse: true}) ||
		!slices.Equal(policy.AllowedRequests, []service.OAuthRequest{{Method: "GET", Path: "/v1/models"}, {Method: "POST", Path: "/v1/responses"}}) {
		t.Fatalf("incorrect SIWC policy: %+v", policy)
	}
}
