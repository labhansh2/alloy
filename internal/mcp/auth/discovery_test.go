package auth

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIssuerMetadataDiscoveryLocations(t *testing.T) {
	for _, metadataPath := range []string{
		"/.well-known/oauth-authorization-server/team",
		"/.well-known/openid-configuration/team",
		"/team/.well-known/openid-configuration",
	} {
		t.Run(metadataPath, func(t *testing.T) {
			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				base := "http://" + r.Host

				w.Header().Set("Content-Type", "application/json")

				switch r.URL.Path {
				case "/.well-known/oauth-protected-resource/tools":
					_, _ = fmt.Fprintf(w, `{"resource":%q,"authorization_servers":[%q]}`, base+"/tools", base+"/team")
				case metadataPath:
					_, _ = fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"response_types_supported":["code"],"code_challenge_methods_supported":["S256"]}`, base+"/team", base+"/authorize", base+"/token")
				default:
					http.NotFound(w, r)
				}
			}))
			defer remote.Close()

			manager, err := New(Config{URL: remote.URL + "/tools", Issuer: remote.URL + "/team", Store: &memoryStore{}})
			if err != nil {
				t.Fatal(err)
			}

			metadata, err := manager.discover(context.Background())
			if err != nil {
				t.Fatal(err)
			}

			if metadata.Issuer != remote.URL+"/team" {
				t.Fatal("discovery lost issuer binding")
			}
		})
	}
}
