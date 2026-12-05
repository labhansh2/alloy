package http

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOriginAndRedirectBoundaries(t *testing.T) {
	calls := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++

		http.Redirect(w, r, "/again", http.StatusFound)
	}))
	defer server.Close()

	base := Transport(0)
	defer base.CloseIdleConnections()

	allowed := []string{server.URL}
	client := &http.Client{Transport: Origins(base, allowed...), CheckRedirect: RejectRedirect}
	allowed[0] = "https://other.invalid"

	if _, err := client.Get(server.URL); err == nil || calls != 1 {
		t.Fatalf("redirect followed or copied allowlist lost: calls=%d err=%v", calls, err)
	}

	for _, target := range []string{"https://other.invalid", "http://user:secret@" + server.Listener.Addr().String()} {
		if _, err := client.Get(target); err == nil {
			t.Fatal("unapproved destination accepted")
		}
	}

	r, _ := http.NewRequest(http.MethodGet, server.URL, nil)

	r.Host = "other.invalid"
	if _, err := client.Do(r); err == nil || calls != 1 {
		t.Fatal("host override accepted")
	}
}

func TestEndpointPolicy(t *testing.T) {
	for _, value := range []string{"http://example.com", "http://localhost", "https://user:secret@example.com", "https://example.com?key=secret", "https://example.com#fragment"} {
		if _, err := URL(value); err == nil {
			t.Fatalf("accepted %s", value)
		}
	}

	for _, value := range []string{"https://example.com/api", "http://127.0.0.1:8080", "http://[::1]:8080"} {
		if _, err := URL(value); err != nil {
			t.Fatal(err)
		}
	}
}
