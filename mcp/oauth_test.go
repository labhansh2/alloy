package mcp_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"alloy/credentials"
	"alloy/mcp"
)

type untouchedStore struct{ t *testing.T }

func (s untouchedStore) WithRecord(context.Context, func(credentials.Record) error) error {
	s.t.Error("construction or environment override touched the store")
	return errors.New("unexpected store access")
}

func TestOAuthConstructionAndEnvironmentOverride(t *testing.T) {
	t.Setenv("ALLOY_TEST_MCP_OVERRIDE", "dedicated-token")

	config, err := mcp.OAuth(mcp.OAuthConfig{
		URL: "https://resource.example/mcp", Store: untouchedStore{t},
		Issuer: "https://issuer.example/team", ClientID: "public-client",
		RedirectURL: "http://127.0.0.1:54321/oauth/callback", Scopes: []string{"read"},
		TokenEnv: "ALLOY_TEST_MCP_OVERRIDE", IdentityFields: []string{"account"},
	})
	if err != nil {
		t.Fatal(err)
	}

	if config.URL != "https://resource.example/mcp" || config.Auth == nil || config.Login == nil || config.CheckAuth == nil {
		t.Fatal("OAuth facade lost callbacks or endpoint")
	}

	if err := config.CheckAuth(context.Background()); err != nil {
		t.Fatal(err)
	}

	if err := config.Login(context.Background(), mcp.LoginOptions{Method: "browser"}); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest("POST", config.URL, nil)
	if err := config.Auth(r); err != nil || r.Header.Get("Authorization") != "Bearer dedicated-token" {
		t.Fatalf("override mapping failed: %v", err)
	}
}

func TestOAuthRejectsInvalidConfiguration(t *testing.T) {
	for _, configure := range []func(*mcp.OAuthConfig){
		func(c *mcp.OAuthConfig) { c.Store = nil },
		func(c *mcp.OAuthConfig) { c.Issuer = "http://issuer.example" },
		func(c *mcp.OAuthConfig) { c.ResourceMetadataURL = "https://foreign.example/metadata" },
		func(c *mcp.OAuthConfig) { c.ClientID = "missing-redirect" },
		func(c *mcp.OAuthConfig) { c.Scopes = []string{"bad scope"} },
		func(c *mcp.OAuthConfig) { c.IntrospectionURL = "https://foreign.example/introspect" },
	} {
		config := mcp.OAuthConfig{URL: "https://resource.example/mcp", Store: untouchedStore{t}}
		configure(&config)

		if _, err := mcp.OAuth(config); err == nil {
			t.Fatal("invalid public OAuth configuration accepted")
		}
	}
}
