package server_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"alloy/provider"
	"alloy/provider/anthropic"
	"alloy/provider/deepseek"
	"alloy/provider/google"
	"alloy/provider/groq"
	"alloy/provider/openai"
	"alloy/provider/opencode"
	"alloy/provider/openrouter"
	"alloy/provider/vercel"
	"alloy/provider/xai"
	"alloy/server"
	"alloy/service"

	native "github.com/openai/openai-go/v3"
)

func TestGatewaySDKProviderDefaults(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "ambient-key")
	t.Setenv("GOOGLE_API_KEY", "ambient-key")
	t.Setenv("ANTHROPIC_API_KEY", "ambient-key")

	for _, tt := range []struct {
		name, endpoint, header string
		config                 provider.Config
	}{
		{"openai", "https://api.openai.com/v1", "Authorization", openai.Provider()},
		{"google", "https://generativelanguage.googleapis.com", "X-Goog-Api-Key", google.Provider()},
		{"anthropic", "https://api.anthropic.com", "X-Api-Key", anthropic.Provider()},
		{"xai", "https://api.x.ai/v1", "Authorization", xai.Provider()},
		{"openrouter", "https://openrouter.ai/api/v1", "Authorization", openrouter.Provider()},
		{"vercel", "https://ai-gateway.vercel.sh/v1", "Authorization", vercel.Provider()},
		{"opencode-zen", "https://opencode.ai/inference/openai/v1", "Authorization", opencode.Provider()},
		{"opencode-go", "https://opencode.ai/inference/go/openai/v1", "Authorization", opencode.Go()},
		{"groq", "https://api.groq.com/openai/v1", "Authorization", groq.Provider()},
		{"deepseek", "https://api.deepseek.com", "Authorization", deepseek.Provider()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.config.BaseURL != tt.endpoint || tt.config.AuthPolicy.APIKeyHeader != tt.header ||
				tt.config.Auth == nil || tt.config.Auth.AuthMethod() != "api_key" {
				t.Fatal("incorrect endpoint or declarative bearer configuration")
			}

			srv := server.New(server.WithCredentialStore("provider/"+tt.name, &authMemoryStore{}))
			if err := srv.AddProvider(tt.name, tt.config); err != nil {
				t.Fatal(err)
			}

			status, err := srv.AuthStatus(t.Context(), "provider/"+tt.name)
			if err != nil || status.State != "setup_required" || status.Setup.Method != "api_key" ||
				status.Setup.URL == "" || status.Setup.Environment != "" {
				t.Fatal(status, err)
			}
			// Presets supply key defaults, not a blanket ban on an explicitly
			// configured public-client OAuth flow supported by the upstream.
			config := tt.config
			config.Auth = service.OAuth{AuthorizationURL: "https://auth.example.com/authorize", TokenURL: "https://auth.example.com/token", ClientID: "public-client", RedirectURL: "http://127.0.0.1:19876/callback"}

			oauthServer := server.New(server.WithCredentialStore("provider/"+tt.name, &authMemoryStore{}))
			if err := oauthServer.AddProvider(tt.name, config); err != nil {
				t.Fatal("preset rejected configured OAuth", err)
			}
		})
	}
}

func TestGatewaySDKNativeChatThroughProvider(t *testing.T) {
	t.Setenv("TEST_ROUTER_KEY", "upstream-key")

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer upstream-key" {
			t.Error("native path or upstream authority lost")
		}

		data, err := io.ReadAll(r.Body)
		if err != nil || !strings.Contains(string(data), `"model":"vendor-model"`) {
			t.Error("native model request lost", err)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"test-completion","object":"chat.completion","choices":[]}`)
	}))
	defer upstream.Close()

	config := openrouter.Provider(openrouter.WithAuth(service.APIKey{Source: service.Environment("TEST_ROUTER_KEY")}))
	config.BaseURL = upstream.URL + "/api/v1"

	srv := server.New()
	if err := srv.AddProvider("router", config); err != nil {
		t.Fatal(err)
	}

	token := strings.Repeat("r", 32)
	if err := srv.AddClient("sdk", server.Client{Token: token, Providers: []string{"router"}}); err != nil {
		t.Fatal(err)
	}

	consumer := httpNode(t, runHTTPServer(t, srv), token)

	connection, err := consumer.Provider(t.Context(), "router")
	if err != nil {
		t.Fatal(err)
	}

	client := openrouter.Client(connection)

	completion, err := client.Chat.Completions.New(t.Context(), native.ChatCompletionNewParams{
		Model:    "vendor-model",
		Messages: []native.ChatCompletionMessageParamUnion{native.UserMessage("ping")},
	})
	if err != nil || completion.ID != "test-completion" {
		t.Fatal("native SDK request failed", err)
	}
}
