package server

import (
	"testing"

	"alloy/mcp"
	"alloy/service"
)

// These digests were captured before method construction was split (d5fed04).
func TestAuthBindingFixtures(t *testing.T) {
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
