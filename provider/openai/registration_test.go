package openai_test

import (
	"testing"

	"alloy/provider/openai"
	"alloy/server"
	"alloy/service"
)

func TestConfigureOpenAIWithExplicitEnvironment(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "")

	srv := server.New()
	if err := srv.AddProvider("openai", openai.Provider(openai.WithAuth(service.APIKey{
		Source: service.Environment("OPENAI_API_KEY"),
	}))); err != nil {
		t.Fatal(err)
	}

	status, err := srv.AuthStatus(t.Context(), "provider/openai")
	if err != nil || status.State != "setup_required" || status.Setup.Environment != "OPENAI_API_KEY" {
		t.Fatal(status, err)
	}

	t.Setenv("OPENAI_API_KEY", "test-upstream-key")

	if status, err := srv.AuthStatus(t.Context(), "provider/openai"); err != nil || status.State != "ready" {
		t.Fatal(status, err)
	}
}
