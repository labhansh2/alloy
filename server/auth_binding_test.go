package server

import (
	"testing"

	"alloy/mcp"
	"alloy/service"
)

// These digests were captured before method construction was split (d5fed04).
func TestAuthBindingFixtures(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	for _, tc := range []struct {
		resource string
		auth     service.Auth
		want     string
	}{
		{"http/key", service.APIKey{Header: "x-key", SetupURL: "https://example.com/setup"}, "8e3d2df292da2f71fbfeb0c13d935aaf316ae569a630cb1d7ec31d866b9d78c9"},
		{"provider/env", service.APIKey{Header: "Authorization", Source: service.Environment("TEST_KEY")}, "8b576b6d9aafc640c990882b60375cc7a761ad5e12b97a70c857aafe47ac4261"},
		{"http/oauth", service.OAuth{Issuer: "https://example.com", ClientID: "client", RedirectURL: "http://127.0.0.1:19999/callback", Scopes: []string{"read"}}, "bc023c2ae4316a0dddb838a5e3e69ed0d289579141b7864ad4efdd06c6e0700f"},
		{"mcp/tools", mcp.Authorization{Scopes: []string{"read"}}, "b93bc211a43cee05e25aa3f27718d03b7987f0e5173208eae4090b7ed91d36e8"},
		{"mcp/tools", mcp.NativeAuthorization{}, "efa24ba9533dbf6a1c4db4244e4d062715fc2a49b6007f3eb8e9666f1eb6a088"},
		{"mcp/tools", service.NoAuth{}, "74e130bd3847699eba98098b6d18c75622c6089d112e8fcee99c4f2ed66c48d3"},
	} {
		t.Run(tc.auth.AuthMethod(), func(t *testing.T) {
			srv := New(WithName("fixture"))

			account := "work"
			if tc.resource == "http/key" {
				account = ""
			}

			runtime, _, err := srv.compileAuthLocked(tc.resource, "https://example.com/v1", tc.auth, service.Policy{Account: account})
			if err != nil {
				t.Fatal(err)
			}

			if runtime.binding != tc.want {
				t.Errorf("%s: got %s", tc.want, runtime.binding)
			}
		})
	}
}

func TestSharedKeyRuntimeRequiresCompatibleConsumer(t *testing.T) {
	srv := New()
	if err := srv.AddAuth("shared", service.APIKey{Source: service.Environment("TEST_SHARED_KEY")}); err != nil {
		t.Fatal(err)
	}

	const endpoint = "https://example.com/v1"

	ref := service.Use("shared", service.Header("X-Key"))
	policy := service.Policy{Account: "work"}

	srv.mu.Lock()
	defer srv.mu.Unlock()

	first, id, err := srv.compileAuthLocked("http/first", endpoint, ref, policy)
	if err != nil {
		t.Fatal(err)
	}

	srv.commitAuthLocked(id, "http/first", first)

	for _, tc := range []struct {
		name   string
		ref    service.Reference
		policy service.Policy
	}{
		{"application", service.Use("shared", service.Bearer()), policy},
		{"account", ref, service.Policy{Account: "other"}},
		{"method restriction", ref, service.Policy{Account: "work", Methods: []string{"oauth"}}},
		{"header restriction", ref, service.Policy{Account: "work", APIKeyHeader: "Authorization"}},
	} {
		if _, _, err := srv.compileAuthLocked("provider/next", endpoint, tc.ref, tc.policy); err == nil {
			t.Errorf("accepted conflicting %s", tc.name)
		}
	}

	policy.APIKeyHeader = "x-key"

	next, _, err := srv.compileAuthLocked("provider/next", endpoint, service.Use("shared"), policy)
	if err != nil || next != first {
		t.Fatal("compatible default did not reuse runtime", err)
	}
}
