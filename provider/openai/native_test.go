package openai_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"alloy/provider"
	"alloy/provider/openai"
)

func TestNativeClientUsesAlloyAuth(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" || r.Header.Get("Authorization") != "Bearer alloy-token" {
			t.Error("native client connection settings were not applied")
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"data":[],"object":"list"}`)
	}))
	defer upstream.Close()

	client := openai.Client(provider.NewConnection(upstream.URL+"/", "alloy-token"))
	if _, err := client.Models.List(context.Background()); err != nil {
		t.Fatal(err)
	}
}
