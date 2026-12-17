package main

import (
	"reflect"
	"testing"

	"alloy/internal/provider/presets"
	"alloy/internal/serverdefinition"
	"alloy/server"
)

// Every built-in provider must take the same path through authoring, preset
// expansion, SDK composition, and catalog inspection.
func TestAllProviderPresetsShareConfiguration(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--clean", "--name", "work")
	command(t, "work", "stop")

	for _, name := range presets.Names() {
		t.Run(name, func(t *testing.T) {
			authorCommand(t, "work", "providers", "add", name)

			cfg, err := readConfig(root, "work")
			if err != nil {
				t.Fatal(err)
			}

			if cfg.Definition.Resources[name].Use != "alloy."+name {
				t.Fatal("authoring did not select the provider preset")
			}

			resolved, err := cfg.Definition.Resolve()
			if err != nil {
				t.Fatal(err)
			}

			preset, _ := presets.Lookup(name)

			resource := resolved.Resources[name]
			if resource.Adapter != name || resource.Endpoint != preset.Endpoint || resource.Auth.Driver != "api_key" || resource.Auth.Apply.Name != preset.APIKeyHeader {
				t.Fatal("definition did not use the registered provider defaults", resource)
			}

			// Compile only this provider so unrelated keyring state cannot affect
			// the SDK constructor/default-policy check.
			cfg.Definition.Resources = map[string]serverdefinition.Resource{name: cfg.Definition.Resources[name]}

			srv, err := composeWithOptions(cfg, []server.Option{server.WithCredentialStore("provider/"+name, &compositionStore{})})
			if err != nil {
				t.Fatal(err)
			}

			status, err := srv.AuthStatus(t.Context(), "provider/"+name)
			if err != nil || status.Setup.Method != "api_key" || status.Setup.URL != preset.SetupURL {
				t.Fatal("SDK constructor disagrees with the registered defaults", status, err)
			}

			matches := 0

			for _, entry := range supportedCapabilities(&cfg) {
				if entry.Kind == "provider" && entry.ID == "alloy."+name {
					matches++

					if !reflect.DeepEqual(entry.Instances, []string{name}) {
						t.Fatal("catalog did not resolve the preset instance", entry)
					}
				}
			}

			if matches != 1 {
				t.Fatal("provider must have exactly one catalog entry", matches)
			}
		})
	}
}

func TestAuthorOpenAISignInWithChatGPT(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--clean", "--name", "work")
	command(t, "work", "stop")

	rejectAuthorCommand(t, "work", "providers", "add", "google", "--auth", "openai_siwc")
	rejectAuthorCommand(t, "work", "providers", "add", "openai", "--auth", "openai_siwc", "--client-id", "custom")
	authorCommand(t, "work", "providers", "add", "openai", "--auth", "openai_siwc", "--verify-path", "models")

	cfg, err := readConfig(root, "work")
	if err != nil {
		t.Fatal(err)
	}

	srv, err := composeWithOptions(cfg, []server.Option{server.WithCredentialStore("provider/openai", &compositionStore{})})
	if err != nil {
		t.Fatal(err)
	}

	status, err := srv.AuthStatus(t.Context(), "provider/openai")
	if err != nil || status.State != "setup_required" || status.Setup.Method != "openai_siwc" {
		t.Fatal(status, err)
	}
}
