package serverdefinition

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func document(resources string) string {
	return `{"schema_version":1,"name":"test","access":{"mode":"same_user"},"resources":` + resources + `}`
}

func TestFixtures(t *testing.T) {
	paths, err := filepath.Glob("testdata/*.json")
	if err != nil || len(paths) == 0 {
		t.Fatalf("fixtures: %v", err)
	}

	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			d, err := Decode(strings.NewReader(string(data)))
			if err != nil {
				t.Fatal(err)
			}

			resolved, err := d.Resolve()
			if err != nil {
				t.Fatal(err)
			}

			again, err := resolved.Resolve()
			if err != nil || !reflect.DeepEqual(resolved, again) {
				t.Fatalf("resolution is not idempotent: %v", err)
			}
		})
	}
}

func TestPresetExpansionAndOwnership(t *testing.T) {
	d, err := Decode(strings.NewReader(document(`{
		"personal":{"use":"alloy.openai"},
		"work":{"use":"alloy.openai","auth":{"driver":"api_key","source":{"type":"environment","env":"OPENAI_WORK_API_KEY"}}},
		"notion":{"kind":"mcp","endpoint":"https://mcp.notion.com/mcp"}
	}`)))
	if err != nil {
		t.Fatal(err)
	}

	before, _ := json.Marshal(d)

	resolved, err := d.Resolve()
	if err != nil {
		t.Fatal(err)
	}

	personal := resolved.Resources["personal"]
	if personal.Use != "" || personal.Kind != "provider" || personal.Adapter != "openai" || personal.Endpoint != "https://api.openai.com/v1" || personal.Auth.Driver != "openai" || personal.Auth.Method != "browser" || personal.Auth.Source.Type != "managed" {
		t.Fatalf("unexpected preset expansion: %#v", personal)
	}

	work := resolved.Resources["work"]
	if work.Auth.Method != "" || work.Auth.Driver != "api_key" || work.Auth.Source.Env != "OPENAI_WORK_API_KEY" || work.Auth.Apply.Name != "Authorization" {
		t.Fatalf("override was merged with browser fields: %#v", work.Auth)
	}

	if resolved.Resources["notion"].Auth.Mode != "mcp_native" {
		t.Fatal("omitted MCP auth did not select native negotiation")
	}

	work.Auth.Source.Env = "CHANGED"
	resolved.Resources["other"] = personal

	after, _ := json.Marshal(d)
	if string(before) != string(after) {
		t.Fatal("resolving or mutating expanded data changed authored definition")
	}
}

func TestInvalidDefinitions(t *testing.T) {
	cases := map[string]string{
		"unknown root field":       `{"schema_version":1,"name":"test","access":{"mode":"same_user"},"resources":{},"token":"secret"}`,
		"case insensitive field":   `{"schema_version":1,"Name":"test","access":{"mode":"same_user"},"resources":{}}`,
		"duplicate root key":       `{"schema_version":1,"name":"test","name":"other","access":{"mode":"same_user"},"resources":{}}`,
		"escaped duplicate key":    document(`{"a":{"kind":"mcp","endpoint":"https://example.com/mcp","\u006bind":"http"}}`),
		"unknown nested field":     document(`{"a":{"use":"alloy.openai","auth":{"driver":"api_key","token":"secret"}}}`),
		"unknown preset":           document(`{"a":{"use":"alloy.other"}}`),
		"conflicting preset kind":  document(`{"a":{"use":"alloy.openai","kind":"http"}}`),
		"conflicting adapter":      document(`{"a":{"use":"alloy.openai","adapter":"google"}}`),
		"retargeted preset":        document(`{"a":{"use":"alloy.openai","endpoint":"https://evil.example/v1"}}`),
		"unknown kind":             document(`{"a":{"kind":"grpc","endpoint":"https://example.com"}}`),
		"missing HTTP auth":        document(`{"a":{"kind":"http","endpoint":"https://example.com"}}`),
		"null MCP auth":            document(`{"a":{"kind":"mcp","endpoint":"https://example.com","auth":null}}`),
		"null resource":            document(`{"a":null}`),
		"null resources":           document(`null`),
		"missing resources":        `{"schema_version":1,"name":"test","access":{"mode":"same_user"}}`,
		"newer version":            `{"schema_version":2,"name":"test","access":{"mode":"same_user"},"resources":{}}`,
		"missing access":           `{"schema_version":1,"name":"test","resources":{}}`,
		"remote access":            `{"schema_version":1,"name":"test","access":{"mode":"public"},"resources":{}}`,
		"invalid alias":            document(`{"../a":{"use":"alloy.openai"}}`),
		"integer resource":         document(`{"a":1}`),
		"unsupported noauth":       document(`{"a":{"use":"alloy.openai","auth":{"mode":"none"}}}`),
		"native mode on HTTP":      document(`{"a":{"kind":"http","endpoint":"https://example.com","auth":{"mode":"mcp_native"}}}`),
		"mixed auth variants":      document(`{"a":{"use":"alloy.openai","auth":{"mode":"none","driver":"api_key"}}}`),
		"empty disallowed field":   document(`{"a":{"use":"alloy.openai","auth":{"driver":"openai","token_url":""}}}`),
		"unknown source":           document(`{"a":{"use":"alloy.openai","auth":{"driver":"api_key","source":{"type":"file"}}}}`),
		"implicit environment":     document(`{"a":{"use":"alloy.openai","auth":{"driver":"api_key","source":{"type":"environment"}}}}`),
		"invalid environment":      document(`{"a":{"use":"alloy.openai","auth":{"driver":"api_key","source":{"type":"environment","env":"KEY=value"}}}}`),
		"managed environment":      document(`{"a":{"use":"alloy.openai","auth":{"driver":"api_key","source":{"type":"managed","env":"KEY"}}}}`),
		"environment browser":      document(`{"a":{"use":"alloy.openai","auth":{"driver":"openai","source":{"type":"environment","env":"KEY"}}}}`),
		"method substitution":      document(`{"a":{"use":"alloy.openai","auth":{"driver":"openai","method":"token"}}}`),
		"missing header":           document(`{"a":{"kind":"http","endpoint":"https://example.com","auth":{"driver":"api_key"}}}`),
		"transport header":         document(`{"a":{"kind":"http","endpoint":"https://example.com","auth":{"driver":"api_key","apply":{"type":"header","name":"Host"}}}}`),
		"header injection":         document(`{"a":{"kind":"http","endpoint":"https://example.com","auth":{"driver":"api_key","apply":{"type":"header","name":"X-Key\r\nBad"}}}}`),
		"provider header override": document(`{"a":{"use":"alloy.openai","auth":{"driver":"api_key","apply":{"type":"header","name":"X-Key"}}}}`),
		"missing profile":          document(`{"a":{"use":"alloy.openai","auth":{"profile":"missing"}}}`),
		"negative limits":          document(`{"a":{"use":"alloy.openai","limits":{"timeout_seconds":-1}}}`),
		"duration overflow":        document(`{"a":{"use":"alloy.openai","limits":{"timeout_seconds":9223372037}}}`),
		"upload overflow":          document(fmt.Sprintf(`{"a":{"use":"alloy.openai","limits":{"max_request_bytes":%d}}}`, int64(math.MaxInt64))),
		"fractional integer":       document(`{"a":{"use":"alloy.openai","limits":{"max_request_bytes":1.5}}}`),
		"trailing document":        document(`{}`) + `{}`,
		"truncated JSON":           `{"schema_version":`,
		"invalid UTF8":             document(`{}`) + "\xff",
		"invalid top type":         `[]`,
	}

	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Decode(strings.NewReader(input))

			var fieldError *Error
			if !errors.As(err, &fieldError) {
				t.Fatalf("expected safe field error, got %v", err)
			}
		})
	}
}

func TestEndpointSafety(t *testing.T) {
	for _, endpoint := range []string{
		"http://example.com/mcp", "http://localhost/mcp", "https://user:secret@example.com/mcp",
		"https://example.com/mcp?token=secret", "https://example.com/mcp?", "https://example.com/mcp#secret",
		"https://example.com/a/../mcp", "https://example.com/a/%2e%2e/mcp", "https://example.com/%252e/mcp",
		"https://example.com/a%2fmcp", "file:///mcp",
		"https://example.com/mcp#", "https://example.com:/mcp", "https://example.com:0/mcp", "https://example.com:65536/mcp",
	} {
		t.Run(endpoint, func(t *testing.T) {
			resource, _ := json.Marshal(map[string]any{"a": map[string]any{"kind": "mcp", "endpoint": endpoint}})
			if _, err := Decode(strings.NewReader(document(string(resource)))); err == nil {
				t.Fatal("unsafe endpoint accepted")
			}
		})
	}

	for _, endpoint := range []string{"https://example.com/mcp", "http://127.0.0.1:3001/mcp", "http://[::1]:3001/mcp"} {
		if !validEndpoint(endpoint) {
			t.Errorf("safe endpoint rejected: %s", endpoint)
		}
	}
}

func TestSharedAuth(t *testing.T) {
	base := `{"schema_version":1,"name":"test","access":{"mode":"same_user"},"auth":{"shared":{"driver":"api_key"}},"resources":%s}`
	resource := `{"kind":"http","endpoint":%q,"auth":{"profile":"shared","apply":{"type":"header","name":%q}}}`

	for _, test := range []struct {
		name, endpoint, header string
		valid                  bool
	}{
		{"same origin and header", "https://example.com/b", "x-key", true},
		{"different origin", "https://other.example/b", "X-Key", false},
		{"different application", "https://example.com/b", "Authorization", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			resources := `{"a":` + fmt.Sprintf(resource, "https://example.com/a", "X-Key") + `,"b":` + fmt.Sprintf(resource, test.endpoint, test.header) + `}`

			_, err := Decode(strings.NewReader(fmt.Sprintf(base, resources)))
			if (err == nil) != test.valid {
				t.Fatalf("valid=%v, err=%v", test.valid, err)
			}
		})
	}

	cycle := `{"schema_version":1,"name":"test","access":{"mode":"same_user"},"resources":{},"auth":{"a":{"profile":"b"},"b":{"profile":"a"}}}`
	if _, err := Decode(strings.NewReader(cycle)); err == nil {
		t.Fatal("profile references/cycles must not be accepted inside profiles")
	}
}

func TestOAuthValidation(t *testing.T) {
	for name, auth := range map[string]string{
		"missing client":       `{"driver":"oauth","issuer":"https://issuer.example"}`,
		"missing endpoints":    `{"driver":"oauth","client_id":"app","redirect_url":"http://127.0.0.1:3000/callback"}`,
		"partial endpoints":    `{"driver":"oauth","issuer":"https://issuer.example","authorization_url":"https://issuer.example/auth","client_id":"app","redirect_url":"http://127.0.0.1:3000/callback"}`,
		"foreign endpoints":    `{"driver":"oauth","issuer":"https://issuer.example","authorization_url":"https://other.example/auth","token_url":"https://issuer.example/token","client_id":"app","redirect_url":"http://127.0.0.1:3000/callback"}`,
		"nonliteral redirect":  `{"driver":"oauth","issuer":"https://issuer.example","client_id":"app","redirect_url":"http://localhost:3000/callback"}`,
		"empty scope":          `{"driver":"oauth","issuer":"https://issuer.example","client_id":"app","redirect_url":"http://127.0.0.1:3000/callback","scopes":[""]}`,
		"whitespace scope":     `{"driver":"oauth","issuer":"https://issuer.example","client_id":"app","redirect_url":"http://127.0.0.1:3000/callback","scopes":["read write"]}`,
		"generic OAuth on MCP": `{"driver":"oauth","issuer":"https://issuer.example","client_id":"app","redirect_url":"http://127.0.0.1:3000/callback"}`,
	} {
		t.Run(name, func(t *testing.T) {
			kind := "http"
			if name == "generic OAuth on MCP" {
				kind = "mcp"
			}

			input := document(fmt.Sprintf(`{"a":{"kind":%q,"endpoint":"https://example.com","auth":%s}}`, kind, auth))
			if _, err := Decode(strings.NewReader(input)); err == nil {
				t.Fatal("invalid OAuth accepted")
			}
		})
	}

	for name, auth := range map[string]string{
		"foreign resource metadata": `{"driver":"mcp_oauth","resource_metadata_url":"https://other.example/metadata"}`,
		"foreign introspection":     `{"driver":"mcp_oauth","introspection_url":"https://other.example/introspect"}`,
		"partial MCP client":        `{"driver":"mcp_oauth","client_id":"app"}`,
		"insecure issuer":           `{"driver":"mcp_oauth","issuer":"http://127.0.0.1:3000"}`,
	} {
		t.Run(name, func(t *testing.T) {
			input := document(`{"a":{"kind":"mcp","endpoint":"https://example.com/mcp","auth":` + auth + `}}`)
			if _, err := Decode(strings.NewReader(input)); err == nil {
				t.Fatal("invalid MCP authorization accepted")
			}
		})
	}
}

func TestHarnessReferences(t *testing.T) {
	for name, profile := range map[string]string{
		"missing provider": `{"provider":"missing","codex":{}}`,
		"wrong kind":       `{"provider":"notion","codex":{}}`,
		"missing MCP":      `{"provider":"openai","mcp":["missing"],"codex":{}}`,
		"duplicate MCP":    `{"provider":"openai","mcp":["notion","notion"],"codex":{}}`,
		"two harnesses":    `{"provider":"openai","codex":{},"opencode":{"model":"model","api":"openai-responses"}}`,
		"missing harness":  `{"provider":"openai"}`,
		"unknown API":      `{"provider":"openai","opencode":{"model":"model","api":"unknown"}}`,
		"empty model":      `{"provider":"openai","opencode":{"model":" ","api":"openai-responses"}}`,
		"unknown option":   `{"provider":"openai","codex":{"command":"execute"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			input := `{"schema_version":1,"name":"test","access":{"mode":"same_user"},"resources":{"openai":{"use":"alloy.openai"},"notion":{"kind":"mcp","endpoint":"https://example.com/mcp"}},"harness_profiles":{"research":` + profile + `}}`
			if _, err := Decode(strings.NewReader(input)); err == nil {
				t.Fatal("invalid harness accepted")
			}
		})
	}
}

func TestBoundedAndSanitizedDecoding(t *testing.T) {
	for _, input := range []string{
		strings.Repeat(" ", MaxBytes+1),
		strings.Repeat("[", 66) + strings.Repeat("]", 66),
		document(`{"a":{"kind":"mcp","endpoint":"https://user:secret@example.com"}}`),
		document(`{"a":{"use":"alloy.openai","secret":"value"}}`),
		`{"secret":`,
	} {
		_, err := Decode(strings.NewReader(input))
		if err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "value") || strings.Contains(err.Error(), "user:") {
			t.Fatalf("missing or unsafe diagnostic: %v", err)
		}
	}

	_, err := Decode(failingReader{})
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("reader error leaked: %v", err)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("secret") }

func FuzzDecode(f *testing.F) {
	f.Add(document(`{"openai":{"use":"alloy.openai"}}`))
	f.Add(document(`{}`))
	f.Add(`{"schema_version":1}`)
	f.Fuzz(func(t *testing.T, input string) {
		d, err := Decode(strings.NewReader(input))
		if err != nil {
			return
		}

		if _, err := d.Resolve(); err != nil {
			t.Fatalf("decoded definition cannot resolve: %v", err)
		}
	})
}
