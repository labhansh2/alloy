package mcp

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestNativeHTTPClientCredentialBoundary(t *testing.T) {
	const token = "alloy-client-secret"

	var calls atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)

		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("missing Alloy authentication")
		}

		w.Header().Set("Location", "/elsewhere")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer upstream.Close()

	c := NewConnection(upstream.URL, token)
	if strings.Contains(fmt.Sprintf("%v %+v %#v", c, c, c), token) {
		t.Fatal("credential leaked in formatting")
	}

	client := c.HTTPClient()
	if client.Timeout != 0 {
		t.Fatal("client cuts off SSE with a total timeout")
	}

	response, err := client.Get(c.URL())
	if err == nil {
		response.Body.Close()
		t.Fatal("redirect followed")
	}

	if calls.Load() != 1 {
		t.Fatal("redirect reached another endpoint")
	}

	if _, err := client.Get(c.URL() + "/elsewhere"); err == nil {
		t.Fatal("credential transport allowed another endpoint")
	}

	if calls.Load() != 1 {
		t.Fatal("unexpected request reached upstream")
	}
}
