package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"alloy/internal/serverdefinition"
	"alloy/internal/wire"
	"alloy/mcp"
	"alloy/service"
)

func TestCredentialHeaderGoJSONParity(t *testing.T) {
	var calls atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		calls.Add(1)
	}))
	defer upstream.Close()

	for _, tc := range []struct {
		header   string
		commonOK bool
		mcpOK    bool
	}{
		{"hOsT", false, false},
		{"pRoXy-CoNnEcTiOn", false, false},
		{"sEt-CoOkIe", false, false},
		{"x-FoRwArDeD-PoRt", false, false},
		{"X-Original-Forwarded-For", false, false},
		{"x-ReaL-iP", false, false},
		{"CF-Connecting-IP", false, false},
		{"bAd:header", false, false},
		{"mCp-SeSsIoN-iD", true, false},
		{"mCp-PrOtOcOl-VeRsIoN", true, false},
		{"Mcp-Method", true, false},
		{"Mcp-Name", true, false},
		{"mCp-PaRaM-Custom", true, false},
		{"LaSt-EvEnT-id", true, false},
		{"Accept", true, false},
		{"Authorization", true, true},
		{"x-gOoG-aPi-KeY", true, true},
		{"x-CuStOm-Key", true, true},
	} {
		for _, mode := range []string{"inline", "named", "reference application"} {
			t.Run(tc.header+"/"+mode, func(t *testing.T) {
				srv := New()
				key := service.APIKey{Header: tc.header, Source: service.Environment("PLACEMENT_TEST_KEY")}
				app := &serverdefinition.Application{Type: "header", Name: tc.header}
				profile := serverdefinition.Auth{
					Driver: "api_key", Apply: app,
					Source: &serverdefinition.Source{Type: "environment", Env: "PLACEMENT_TEST_KEY"},
				}
				goAuth, jsonAuth := service.Auth(key), profile
				def := serverdefinition.Definition{
					SchemaVersion: serverdefinition.Version, Name: "test",
					Access:    serverdefinition.Access{Mode: "same_user"},
					Resources: make(map[string]serverdefinition.Resource),
				}

				var goErr error

				if mode != "inline" {
					ref := service.Reference{Profile: "key"}
					jsonAuth = serverdefinition.Auth{Profile: "key"}

					if mode == "reference application" {
						key.Header, profile.Apply = "", nil
						ref.Apply = []service.Application{service.Header(tc.header)}
						jsonAuth.Apply = app
					}

					goAuth = ref
					def.Auth = map[string]serverdefinition.Auth{"key": profile}

					goErr = srv.AddAuth("key", key)
					if tc.commonOK && goErr != nil {
						t.Fatal(goErr)
					}

					if tc.commonOK && !tc.mcpOK {
						// The same endpoint and application are compatible at the
						// binding level; MCP must still validate before runtime reuse.
						if err := srv.AddHTTP("plain", service.HTTP{BaseURL: upstream.URL, Auth: ref}); err != nil {
							t.Fatal(err)
						}

						def.Resources["plain"] = serverdefinition.Resource{Kind: "http", Endpoint: upstream.URL, Auth: &jsonAuth}
					}
				}

				if goErr == nil {
					goErr = srv.AddMCP("tools", mcp.Config{URL: upstream.URL, Auth: goAuth})
				}

				def.Resources["tools"] = serverdefinition.Resource{Kind: "mcp", Endpoint: upstream.URL, Auth: &jsonAuth}

				data, err := json.Marshal(def)
				if err != nil {
					t.Fatal(err)
				}

				_, jsonErr := serverdefinition.Decode(strings.NewReader(string(data)))
				if (goErr == nil) != tc.mcpOK || (jsonErr == nil) != tc.mcpOK {
					t.Fatalf("want accepted=%v; Go: %v, JSON: %v", tc.mcpOK, goErr, jsonErr)
				}
			})
		}
	}

	if calls.Load() != 0 {
		t.Fatal("registration or declaration validation contacted upstream")
	}
}

func TestMCPCredentialHeaderForwarding(t *testing.T) {
	t.Setenv("PLACEMENT_TEST_KEY", "synthetic-key")

	for _, tc := range []struct{ header, value string }{
		{"Authorization", "Bearer synthetic-key"},
		{"X-Custom-Key", "synthetic-key"},
	} {
		t.Run(tc.header, func(t *testing.T) {
			var calls atomic.Int32

			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				call := calls.Add(1)

				if values := r.Header.Values(tc.header); len(values) != 1 || values[0] != tc.value {
					t.Error("upstream did not receive exactly the selected server credential")
				}

				id := r.Header.Get("Mcp-Session-Id")
				if (call == 1 && id != "") || (call == 2 && id != "native-id") {
					t.Error("incorrect upstream session ID")
				}

				w.Header().Set("Mcp-Session-Id", "native-id")
			}))
			defer upstream.Close()

			srv := New()

			auth := service.APIKey{Header: tc.header, Source: service.Environment("PLACEMENT_TEST_KEY")}
			if err := srv.AddMCP("tools", mcp.Config{URL: upstream.URL, Auth: auth}); err != nil {
				t.Fatal(err)
			}

			token := strings.Repeat("a", 32)
			if err := srv.AddClient("app", Client{Token: token, MCP: []string{"tools"}}); err != nil {
				t.Fatal(err)
			}

			exchange := func(method, sessionID string) *httptest.ResponseRecorder {
				r := httptest.NewRequest(method, wire.MCPGatewayPath("tools"), nil)
				r.SetPathValue("mcp", "tools")
				r.Header.Set(tc.header, "caller-key")
				r.Header.Set("Authorization", "Bearer "+token)

				if sessionID != "" {
					r.Header.Set("Mcp-Session-Id", sessionID)
				}

				w := httptest.NewRecorder()
				srv.mcpHandler(w, r)

				return w
			}
			first := exchange(http.MethodPost, "")
			localID := first.Header().Get("Mcp-Session-Id")

			if first.Code != 200 || localID == "" || localID == "native-id" {
				t.Fatalf("session initialization failed: %d", first.Code)
			}

			if second := exchange(http.MethodGet, localID); second.Code != 200 || second.Header().Get("Mcp-Session-Id") != localID || calls.Load() != 2 {
				t.Fatalf("established session failed: %d", second.Code)
			}
		})
	}
}
