package provider_test

import (
	"reflect"
	"testing"

	"alloy/provider"
	"alloy/provider/google"
	"alloy/service"
)

func TestPresetMappingPreservesPolicyAndOwnsCollections(t *testing.T) {
	first := provider.FromPreset("google")
	if !reflect.DeepEqual(first, google.Provider()) {
		t.Fatal("public preset mapping differs from the adapter")
	}

	first.RequiredRequest.StripHeaders[0] = "X-Changed"
	first.RequiredRequest.StripQuery[0] = "changed"

	next := provider.FromPreset("google")
	if next.RequiredRequest.StripHeaders[0] != "X-Goog-User-Project" || next.RequiredRequest.StripQuery[0] != "key" {
		t.Fatal("caller mutated shared preset sanitization")
	}

	auth := service.NoAuth{}

	configured := provider.FromPreset("openai", provider.WithAuth(auth))
	if configured.Auth != auth || configured.AuthPolicy.APIKeyHeader != "Authorization" {
		t.Fatal("explicit authentication lost preset defaults")
	}
}
