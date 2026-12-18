package serverdefinition

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"alloy/internal/provider/presets"

	"github.com/google/jsonschema-go/jsonschema"
)

func editorSchema(t *testing.T) *jsonschema.Resolved {
	t.Helper()

	var schema jsonschema.Schema
	if err := json.Unmarshal(Schema(), &schema); err != nil {
		t.Fatal(err)
	}

	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}

	return resolved
}

func TestEditorSchemaFixtures(t *testing.T) {
	schema := editorSchema(t)

	paths, _ := filepath.Glob("testdata/*.json")
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			var value any
			if err := json.Unmarshal(data, &value); err != nil {
				t.Fatal(err)
			}

			if err := schema.Validate(value); err != nil {
				t.Fatalf("authored fixture does not match editor schema: %v", err)
			}

			d, err := Decode(strings.NewReader(string(data)))
			if err != nil {
				t.Fatal(err)
			}

			resolved, err := d.Resolve()
			if err != nil {
				t.Fatal(err)
			}

			encoded, _ := json.Marshal(resolved)

			_ = json.Unmarshal(encoded, &value)
			if err := schema.Validate(value); err != nil {
				t.Fatalf("expanded definition does not match editor schema: %v", err)
			}
		})
	}
}

func TestEditorSchemaRejectsStructuralErrors(t *testing.T) {
	schema := editorSchema(t)
	for name, input := range map[string]string{
		"unknown field":       document(`{"a":{"use":"alloy.openai","token":"secret"}}`),
		"mixed variants":      document(`{"a":{"use":"alloy.openai","auth":{"driver":"openai","mode":"none"}}}`),
		"null auth":           document(`{"a":{"kind":"mcp","endpoint":"https://example.com","auth":null}}`),
		"wrong case":          document(`{"a":{"Use":"alloy.openai"}}`),
		"conflicting kind":    document(`{"a":{"use":"alloy.openai","kind":"http"}}`),
		"conflicting adapter": document(`{"a":{"use":"alloy.opencode-zen","adapter":"opencode-go"}}`),
		"missing auth":        document(`{"a":{"kind":"http","endpoint":"https://example.com"}}`),
		"empty method":        document(`{"a":{"use":"alloy.openai","auth":{"driver":"openai","method":""}}}`),
		"empty override":      document(`{"a":{"use":"alloy.openai","kind":""}}`),
		"unknown driver":      document(`{"a":{"use":"alloy.openai","auth":{"driver":"custom"}}}`),
		"profile variant":     document(`{"a":{"use":"alloy.openai","auth":{"profile":"account","source":{"type":"managed"}}}}`),
		"negative limit":      document(`{"a":{"use":"alloy.openai","limits":{"timeout_seconds":-1}}}`),
		"managed env":         document(`{"a":{"use":"alloy.openai","auth":{"driver":"api_key","source":{"type":"managed","env":""}}}}`),
		"partial MCP client":  document(`{"a":{"kind":"mcp","endpoint":"https://example.com","auth":{"driver":"mcp_oauth","client_id":"app"}}}`),
	} {
		t.Run(name, func(t *testing.T) {
			var value any
			if err := json.Unmarshal([]byte(input), &value); err != nil {
				t.Fatal(err)
			}

			if err := schema.Validate(value); err == nil {
				t.Fatal("editor schema accepted malformed declaration")
			}

			if _, err := Decode(strings.NewReader(input)); err == nil {
				t.Fatal("Go decoder accepted malformed declaration")
			}
		})
	}
}

func TestSchemaReturnsOwnedCopy(t *testing.T) {
	first := Schema()
	first[0] = 'x'

	if Schema()[0] != '{' {
		t.Fatal("caller mutated embedded schema")
	}
}

func TestEditorSchemaCoversEveryProviderPreset(t *testing.T) {
	schema := editorSchema(t)

	for _, name := range presets.Names() {
		t.Run(name, func(t *testing.T) {
			input := document(`{"inference":{"use":"alloy.` + name + `","adapter":"` + name + `"}}`)

			var value any
			if err := json.Unmarshal([]byte(input), &value); err != nil {
				t.Fatal(err)
			}

			if err := schema.Validate(value); err != nil {
				t.Fatal(err)
			}

			if _, err := Decode(strings.NewReader(input)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGatewayPresetsAndCustomProviderSchema(t *testing.T) {
	schema := editorSchema(t)
	for adapter, endpoint := range map[string]string{
		"xai":          "https://api.x.ai/v1",
		"openrouter":   "https://openrouter.ai/api/v1",
		"vercel":       "https://ai-gateway.vercel.sh/v1",
		"opencode-zen": "https://opencode.ai/inference/openai/v1",
		"opencode-go":  "https://opencode.ai/inference/go/openai/v1",
		"groq":         "https://api.groq.com/openai/v1",
		"deepseek":     "https://api.deepseek.com",
	} {
		t.Run(adapter, func(t *testing.T) {
			text := document(`{"gateway":{"use":"alloy.` + adapter + `"},"custom":{"kind":"provider","endpoint":"http://127.0.0.1:8000/v1","auth":{"mode":"none"},"limits":{"timeout_seconds":20,"max_request_bytes":1200}}}`)

			var value any
			if err := json.Unmarshal([]byte(text), &value); err != nil {
				t.Fatal(err)
			}

			if err := schema.Validate(value); err != nil {
				t.Fatal(err)
			}

			definition, err := Decode(strings.NewReader(text))
			if err != nil {
				t.Fatal(err)
			}

			resolved, err := definition.Resolve()
			if err != nil {
				t.Fatal(err)
			}

			gateway, custom := resolved.Resources["gateway"], resolved.Resources["custom"]
			if gateway.Use != "" || gateway.Adapter != adapter || gateway.Kind != "provider" || gateway.Endpoint != endpoint ||
				gateway.Auth.Driver != "api_key" || gateway.Auth.Apply.Name != "Authorization" || gateway.Auth.Source.Type != "managed" {
				t.Fatalf("wrong gateway preset: %+v", gateway)
			}

			if custom.Adapter != "" || custom.Auth.Mode != "none" || custom.Limits.TimeoutSeconds != 20 || custom.Limits.MaxRequestBytes != 1200 {
				t.Fatalf("wrong custom declaration: %+v", custom)
			}

			data, err := json.Marshal(resolved)
			if err != nil {
				t.Fatal(err)
			}

			if err := json.Unmarshal(data, &value); err != nil {
				t.Fatal(err)
			}

			if err := schema.Validate(value); err != nil {
				t.Fatal(err)
			}

			if _, err := Decode(strings.NewReader(string(data))); err != nil {
				t.Fatalf("resolved definition cannot be replayed: %v", err)
			}
		})
	}
}

func TestGatewayProviderValidation(t *testing.T) {
	for name, resource := range map[string]string{
		"retargeted preset":   `{"use":"alloy.groq","endpoint":"https://example.com"}`,
		"wrong adapter":       `{"use":"alloy.opencode-zen","adapter":"opencode-go"}`,
		"wrong header":        `{"use":"alloy.xai","auth":{"driver":"api_key","apply":{"type":"header","name":"X-Key"}}}`,
		"unsupported method":  `{"use":"alloy.vercel","auth":{"mode":"fallback"}}`,
		"missing endpoint":    `{"kind":"provider","auth":{"mode":"none"}}`,
		"missing auth":        `{"kind":"provider","endpoint":"https://example.com"}`,
		"implicit key header": `{"kind":"provider","endpoint":"https://example.com","auth":{"driver":"api_key"}}`,
		"mcp oauth":           `{"kind":"provider","endpoint":"https://example.com","auth":{"driver":"mcp_oauth"}}`,
		"chatgpt credential":  `{"kind":"provider","endpoint":"https://api.openai.com/v1","auth":{"driver":"openai"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(strings.NewReader(document(`{"gateway":` + resource + `}`))); err == nil {
				t.Fatal("invalid provider binding accepted")
			}
		})
	}
}

func TestHTTPPolicyAndVerificationDefinition(t *testing.T) {
	input := document(`{"api":{"kind":"provider","endpoint":"https://example.com/v1","auth":{"driver":"api_key","apply":{"type":"header","name":"X-Custom-Key"}},"request":{"set_headers":{"X-Version":"2026"},"strip_headers":["X-Caller"],"strip_query":["key"]},"verify":{"path":"models","method":"GET"}}}`)

	var value any
	if err := json.Unmarshal([]byte(input), &value); err != nil {
		t.Fatal(err)
	}

	if err := editorSchema(t).Validate(value); err != nil {
		t.Fatal(err)
	}

	d, err := Decode(strings.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}

	resolved, err := d.Resolve()
	if err != nil {
		t.Fatal(err)
	}

	r := resolved.Resources["api"]
	if r.Request.SetHeaders["X-Version"] != "2026" || r.Verify.Path != "models" {
		t.Fatal(r)
	}

	for _, replacement := range []struct{ old, new string }{
		{`"X-Version":"2026"`, `"X-Custom-Key":"secret"`},
		{`"X-Version":"2026"`, `"Cookie":"secret"`},
		{`"path":"models"`, `"path":"../escape"`},
		{`"method":"GET"`, `"method":"POST"`},
		{`"kind":"provider"`, `"kind":"mcp"`},
	} {
		if _, err := Decode(strings.NewReader(strings.Replace(input, replacement.old, replacement.new, 1))); err == nil {
			t.Fatal("unsafe policy/verification accepted", replacement)
		}
	}
}

func TestConcurrentRequestLimits(t *testing.T) {
	schema := editorSchema(t)

	for _, resource := range []string{
		`"use":"alloy.openai"`,
		`"kind":"http","endpoint":"https://example.com","auth":{"mode":"none"}`,
		`"kind":"mcp","endpoint":"https://example.com","auth":{"mode":"none"}`,
	} {
		for value, valid := range map[string]bool{"-1": false, "0": true, "1": true, "1024": true, "1025": false, "1.5": false, "9223372036854775807": false} {
			input := document(`{"test":{` + resource + `,"limits":{"max_concurrent_requests":` + value + `}}}`)

			var data any
			if err := json.Unmarshal([]byte(input), &data); err != nil {
				t.Fatal(err)
			}

			if err := schema.Validate(data); (err == nil) != valid {
				t.Errorf("schema: %s: %v", input, err)
			}

			d, err := Decode(strings.NewReader(input))
			if err == nil {
				_, err = d.Resolve()
			}

			if (err == nil) != valid {
				t.Errorf("definition: %s: %v", input, err)
			}
		}
	}
}
