package server_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"alloy/mcp"
	"alloy/provider/custom"
	"alloy/server"
	"alloy/service"
)

func TestCustomProviderConfigurationAndLifecycle(t *testing.T) {
	var calls atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		if r.URL.Path != "/inference/generate" || r.Header.Get("X-Inference-Key") != "managed-key" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Prepared") != "yes" {
			t.Error("custom provider did not own upstream credentials and request policy")
		}

		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: native\n\n")
	}))
	defer upstream.Close()

	config := service.HTTP{
		BaseURL: upstream.URL + "/inference", Auth: service.APIKey{Header: "X-Inference-Key", SetupURL: upstream.URL + "/keys"},
		Timeout: 5 * time.Second, MaxRequestBytes: 16,
		Request: service.RequestPolicy{SetHeaders: map[string]string{"X-Prepared": "yes"}},
	}
	registration := custom.Provider(config)

	if registration.Timeout != 5*time.Second || registration.MaxRequestBytes != 16 {
		t.Fatal("custom limits were lost")
	}

	srv := server.New(server.WithCredentialStore("provider/my-inference", &authMemoryStore{}))
	if err := srv.AddProvider("my-inference", registration); err != nil {
		t.Fatal(err)
	}

	status, err := srv.AuthStatus(t.Context(), "provider/my-inference")
	if err != nil || status.State != "setup_required" || status.Setup.URL != upstream.URL+"/keys" {
		t.Fatal(status, err)
	}

	if err := srv.LoginAuth(t.Context(), service.LoginOptions{ReadSecret: func(context.Context) (string, error) {
		return "managed-key", nil
	}}, "provider/my-inference"); err != nil {
		t.Fatal(err)
	}

	token := strings.Repeat("c", 32)
	if err := srv.AddClient("consumer", server.Client{Token: token, Providers: []string{"my-inference"}}); err != nil {
		t.Fatal(err)
	}

	consumer := httpNode(t, runHTTPServer(t, srv), token)
	if _, err := consumer.HTTP(t.Context(), "my-inference"); err == nil {
		t.Fatal("provider grant implied HTTP access")
	}

	connection, err := consumer.Provider(t.Context(), "my-inference")
	if err != nil {
		t.Fatal(err)
	}

	request := func(body string, want int) {
		t.Helper()

		r, _ := http.NewRequestWithContext(t.Context(), "POST", connection.BaseURL()+"generate", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+connection.Token())
		r.Header.Set("X-Inference-Key", "caller-key")

		response, err := connection.HTTPClient().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()

		data, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != want {
			t.Fatal(response.Status, err)
		}

		if want == http.StatusOK && string(data) != "data: native\n\n" {
			t.Fatal("custom provider changed the native response")
		}
	}
	request("{}", http.StatusOK)
	request(strings.Repeat("x", 17), http.StatusRequestEntityTooLarge)

	resources, err := srv.LogoutAuth(t.Context(), "provider/my-inference")
	if err != nil || !reflect.DeepEqual(resources, []string{"provider/my-inference"}) {
		t.Fatal(resources, err)
	}

	request("{}", http.StatusBadGateway)

	if calls.Load() != 1 {
		t.Fatal("rejected request reached upstream", calls.Load())
	}
}

func TestCustomProviderRejectsInvalidConfiguration(t *testing.T) {
	for name, config := range map[string]service.HTTP{
		"missing auth":             {BaseURL: "https://example.com"},
		"invalid URL":              {BaseURL: "http://external.example.com", Auth: service.NoAuth{}},
		"unsupported auth":         {BaseURL: "https://example.com", Auth: mcp.Authorization{}},
		"incompatible application": {BaseURL: "https://example.com", Auth: service.APIKey{Header: "Host"}},
		"invalid limits":           {BaseURL: "https://example.com", Auth: service.NoAuth{}, Timeout: -time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			srv := server.New(server.WithCredentialStore("provider/test", &authMemoryStore{}))
			if err := srv.AddProvider("test", custom.Provider(config)); err == nil {
				t.Fatal("invalid custom registration was accepted")
			}
		})
	}
}
