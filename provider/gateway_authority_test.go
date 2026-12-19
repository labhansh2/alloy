package provider_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"alloy/provider"
	"alloy/provider/anthropic"
	"alloy/provider/google"
	"alloy/provider/openai"

	claude "github.com/anthropics/anthropic-sdk-go/v2"
	claudeoption "github.com/anthropics/anthropic-sdk-go/v2/option"
	openaioption "github.com/openai/openai-go/v3/option"
	"google.golang.org/genai"
)

const (
	gatewayPath = "/alloy/providers/assigned/http/"
	alloyToken  = "test-alloy-client-token"
)

func TestNativeGatewayDestinationOverrides(t *testing.T) {
	for _, sdk := range []struct {
		name string
		call func(context.Context, provider.Connection, string) error
	}{
		{"openai", func(ctx context.Context, conn provider.Connection, base string) error {
			client := openai.Client(conn)
			_, err := client.Models.List(ctx, openaioption.WithBaseURL(base))
			return err
		}},
		{"anthropic", func(ctx context.Context, conn provider.Connection, base string) error {
			client := anthropic.Client(conn)
			_, err := client.Messages.New(ctx, claude.MessageNewParams{
				Model: "test-model", MaxTokens: 32,
				Messages: []claude.MessageParam{claude.NewUserMessage(claude.NewTextBlock("hello"))},
			}, claudeoption.WithBaseURL(base))
			return err
		}},
		{"google", func(ctx context.Context, conn provider.Connection, base string) error {
			client, err := google.Client(ctx, conn)
			if err != nil {
				return err
			}

			_, err = client.Models.GenerateContent(ctx, "test-model", genai.Text("hello"), &genai.GenerateContentConfig{
				HTTPOptions: &genai.HTTPOptions{BaseURL: base},
			})
			return err
		}},
	} {
		t.Run(sdk.name, func(t *testing.T) {
			outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				t.Error("native request reached a foreign origin")
				w.WriteHeader(http.StatusBadRequest)
			}))
			defer outside.Close()

			var allowed atomic.Int32

			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasPrefix(r.URL.Path, gatewayPath) {
					t.Error("native request reached a sibling gateway")
					w.WriteHeader(http.StatusBadRequest)

					return
				}

				if !slices.Equal(r.Header.Values("Authorization"), []string{"Bearer " + alloyToken}) {
					t.Error("gateway did not receive exactly one Alloy credential")
				}

				allowed.Add(1)
				http.Redirect(w, r, outside.URL+r.URL.Path, http.StatusTemporaryRedirect)
			}))
			defer gateway.Close()

			conn := provider.NewConnection(gateway.URL+gatewayPath, alloyToken)
			for _, base := range []string{
				outside.URL + gatewayPath,
				gateway.URL + "/alloy/providers/sibling/http/",
			} {
				err := sdk.call(t.Context(), conn, base)
				if err == nil || !strings.Contains(err.Error(), "only contact its configured Alloy gateway") {
					t.Fatalf("destination override was not rejected by the transport: %v", err)
				}
			}

			err := sdk.call(t.Context(), conn, conn.BaseURL())
			if err == nil || !strings.Contains(err.Error(), "outbound redirects are not supported") {
				t.Fatalf("redirect was not rejected by the client: %v", err)
			}

			if allowed.Load() != 1 {
				t.Fatalf("expected one allowed request, got %d", allowed.Load())
			}
		})
	}
}

func TestProviderHTTPClientAuthority(t *testing.T) {
	var calls atomic.Int32

	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		if r.URL.EscapedPath() != gatewayPath+"models/namespace%2Fmodel" ||
			!slices.Equal(r.Header.Values("Authorization"), []string{"Bearer " + alloyToken}) ||
			r.Header.Get("X-Api-Key") != "" || r.Header.Get("Cookie") != "" {
			t.Error("scoped request lost its escaped path or did not replace caller authority")
		}

		w.WriteHeader(http.StatusNoContent)
	}))
	defer gateway.Close()

	conn := provider.NewConnection(gateway.URL+gatewayPath, alloyToken)
	client := conn.HTTPClient()

	if client.Timeout != 0 {
		t.Fatalf("streaming client has a total timeout of %s", client.Timeout)
	}

	if strings.Contains(fmt.Sprint(client), alloyToken) || strings.Contains(fmt.Sprintf("%#v", client), alloyToken) {
		t.Fatal("client formatting exposed gateway authority")
	}

	for _, path := range []string{
		"/alloy/providers/assigned/http",
		"/alloy/providers/assigned%2Fhttp/models",
		"/alloy/providers/%61ssigned/http/models",
		gatewayPath + "%2e%2e/sibling",
		gatewayPath + "nested%2F..%2Fsibling",
		gatewayPath + "nested%5Cmodel",
		gatewayPath + "nested%252Fmodel",
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, gateway.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}

		if resp, err := client.Do(req); err == nil {
			_ = resp.Body.Close()

			t.Errorf("provider client accepted path %q", path)
		}
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, conn.BaseURL()+"models/namespace%2Fmodel", nil)
	if err != nil {
		t.Fatal(err)
	}

	req.Host = "other.example"
	if resp, err := client.Do(req); err == nil {
		_ = resp.Body.Close()

		t.Fatal("provider client accepted a different Host")
	}

	req.Host = ""
	req.Header["host"] = []string{"other.example"}
	req.Header["authorization"] = []string{"caller-token"}
	req.Header.Set("Authorization", "Bearer another-caller-token")
	req.Header.Set("X-Api-Key", "caller-key")
	req.Header.Set("Cookie", "caller=cookie")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent || calls.Load() != 1 {
		t.Fatal("only the scoped request should have reached the gateway")
	}

	if req.Header.Get("Authorization") != "Bearer another-caller-token" ||
		resp.Request.Header.Get("Authorization") != "Bearer another-caller-token" {
		t.Fatal("wire authority leaked into caller request metadata")
	}
}

func TestOpenAISDKOptionsHaveNoAlloyCredential(t *testing.T) {
	// A trusted integration can replace the HTTP client. That bypasses the
	// transport entirely, so the SDK's own request must not carry the token.
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Authorization"), alloyToken) {
			t.Error("Alloy token was configured in SDK authentication options")
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[],"object":"list"}`)
	}))
	defer destination.Close()

	client := openai.Client(provider.NewConnection(destination.URL+gatewayPath, alloyToken))
	if _, err := client.Models.List(t.Context(), openaioption.WithHTTPClient(destination.Client())); err != nil {
		t.Fatal(err)
	}
}
