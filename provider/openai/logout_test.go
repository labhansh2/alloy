package openai_test

import (
	"net/http/httptest"
	"testing"

	"alloy/provider/openai"

	"github.com/zalando/go-keyring"
)

func TestAPIKeyLoginLogoutAndEnvironmentOptOut(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	t.Setenv("OPENAI_API_KEY", "ambient-key-must-not-restore-login")

	options := []openai.Option{openai.WithAccount("test"), openai.WithoutEnvironmentCredentials()}
	if err := openai.Provider(options...).CheckAuth(t.Context()); err == nil {
		t.Fatal("managed account inherited environment key")
	}

	if err := openai.LoginAPIKey(t.Context(), "saved-account-key", options...); err != nil {
		t.Fatal(err)
	}

	cfg := openai.Provider(options...)

	r := httptest.NewRequest("GET", "https://example.com", nil)
	if err := cfg.Auth(r); err != nil {
		t.Fatal(err)
	}

	if r.Header.Get("Authorization") != "Bearer saved-account-key" {
		t.Fatal("wrong credential used")
	}

	if err := openai.Logout(t.Context(), options...); err != nil {
		t.Fatal(err)
	}

	if err := cfg.CheckAuth(t.Context()); err == nil {
		t.Fatal("logout retained authority or fell back to environment")
	}

	if err := openai.Logout(t.Context(), options...); err != nil {
		t.Fatal("logout is not idempotent:", err)
	}
}
