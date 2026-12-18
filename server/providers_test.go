package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"alloy/provider"
	"alloy/service"
)

func TestProviderAndClientRegistration(t *testing.T) {
	srv := New()
	config := provider.Config{HTTP: service.HTTP{BaseURL: "https://api.example.com/v1", Auth: service.NoAuth{}}}

	for _, name := range []string{"", ".", "..", "bad/name"} {
		if err := srv.AddProvider(name, config); err == nil {
			t.Errorf("invalid provider name %q accepted", name)
		}
	}

	if err := srv.AddProvider("test", config); err != nil {
		t.Fatal(err)
	}

	if err := srv.AddProvider("test", config); err == nil {
		t.Fatal("duplicate provider accepted")
	}

	client := Client{Token: strings.Repeat("a", 32), Providers: []string{"missing"}}
	if err := srv.AddClient("client", client); err == nil {
		t.Fatal("unknown provider grant accepted")
	}

	client.Providers = []string{"test"}
	if err := srv.AddClient("client", client); err != nil {
		t.Fatal(err)
	}

	client.Providers[0] = "changed"
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Authorization", "Bearer "+client.Token)

	who, ok := srv.authenticate(r)
	if !ok || who.name != "client" {
		t.Fatal("registered client was not authenticated")
	}

	if err := srv.AddClient("duplicate-token", client); err == nil {
		t.Fatal("duplicate token accepted")
	}

	srv.mu.Lock()

	for digest, binding := range srv.clients {
		if !binding.allowsProvider("test") || binding.allowsProvider("changed") {
			t.Error("grants alias caller memory")
		}

		binding.expiresAt = time.Now().Add(-time.Second)
		srv.clients[digest] = binding
	}

	srv.mu.Unlock()

	if _, ok := srv.authenticate(r); ok {
		t.Fatal("expired client authenticated")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_ = srv.Run(ctx)

	if err := srv.AddProvider("later", config); err == nil {
		t.Fatal("late registration accepted")
	}

	if err := srv.AddClient("later", Client{Token: strings.Repeat("b", 32)}); err == nil {
		t.Fatal("late client registration accepted")
	}
}

func TestMissingProviderSetupDoesNotBlockServerOrLogin(t *testing.T) {
	srv := New()

	t.Setenv("TEST_MISSING_PROVIDER_KEY", "")

	if err := srv.AddProvider("managed", provider.Config{
		HTTP: service.HTTP{BaseURL: "https://api.example.com/v1", Auth: service.APIKey{Header: "Authorization", Source: service.Environment("TEST_MISSING_PROVIDER_KEY")}},
	}); err != nil {
		t.Fatal(err)
	}

	runEventServer(t, srv)

	status, err := srv.AuthStatus(t.Context(), "provider/managed")
	if err != nil || status.State != "setup_required" {
		t.Fatal(status, err)
	}
}

func TestExplicitLoginDoesNotRaceServerStart(t *testing.T) {
	srv := New()
	entered := make(chan struct{})
	release := make(chan struct{})

	auth := registerTestDriver(t, srv, callbackDriver{
		auth: func(*http.Request) error { return nil },
		login: func(ctx context.Context, options service.LoginOptions) error {
			close(entered)

			select {
			case <-release:
			case <-ctx.Done():
			}

			return nil
		},
	})
	if err := srv.AddProvider("managed", provider.Config{HTTP: service.HTTP{BaseURL: "https://api.example.com/v1", Auth: auth}}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	done := make(chan error, 1)

	go func() { done <- srv.LoginAuth(ctx, service.LoginOptions{}) }()

	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("login did not start")
	}

	if err := srv.Run(ctx); err == nil || srv.Addr() != "" {
		t.Error("server started while login was active")
	}

	close(release)

	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestInvalidClientConfiguration(t *testing.T) {
	for _, config := range []Client{
		{},
		{Token: "short"},
		{Token: strings.Repeat("a", 32) + "\n"},
		{Token: strings.Repeat("a", 32), ExpiresAt: time.Now().Add(-time.Hour)},
	} {
		if err := New().AddClient("client", config); err == nil {
			t.Error("invalid client accepted")
		}
	}
}

func TestCanceledServerDoesNotAuthenticateOrLogin(t *testing.T) {
	srv := New()

	auth := registerTestDriver(t, srv, callbackDriver{
		auth:  func(*http.Request) error { t.Error("startup authenticated upstream"); return nil },
		login: func(context.Context, service.LoginOptions) error { t.Error("startup initiated login"); return nil },
	})
	if err := srv.AddProvider("managed", provider.Config{HTTP: service.HTTP{BaseURL: "https://api.example.com", Auth: auth}}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := srv.Run(ctx); err != nil {
		t.Fatal(err)
	}

	if srv.Addr() != "" {
		t.Fatal("canceled server opened a listener")
	}
}
