package http

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSharedClientPoliciesAndEndpointAuthority(t *testing.T) {
	first, second := Client(time.Second), Client(0)
	if first.Transport != second.Transport || second.Timeout != 0 || first.Timeout != time.Second {
		t.Fatal("transport is not reused or timeout policy leaked between clients")
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer alloy" {
			t.Error("wrong authority")
		}

		_, _ = io.WriteString(w, "ok")
	}))
	defer server.Close()

	client := EndpointClient(server.URL, "alloy")
	defer client.CloseIdleConnections()

	r, _ := http.NewRequest(http.MethodPost, server.URL, strings.NewReader("body"))
	r.Header.Set("Authorization", "Bearer caller")

	response, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}

	response.Body.Close()

	if r.Header.Get("Authorization") != "Bearer caller" {
		t.Fatal("mutated caller headers")
	}

	r.Host = "other.invalid"
	if _, err := client.Do(r); err == nil {
		t.Fatal("host override accepted")
	}
}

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

func TestEndpointPortValidation(t *testing.T) {
	for _, value := range []string{
		"https://example.com",
		"https://example.com/api",
		"https://example.com:1",
		"https://example.com:443",
		"https://example.com:65535",
		"https://[2001:db8::1]",
		"https://[::1]:1",
		"https://[::1]:65535",
		"http://127.0.0.1:8080",
		"http://[::1]:1",
		"http://[::1]:65535",
	} {
		if _, err := URL(value); err != nil {
			t.Errorf("rejected valid endpoint %s: %v", value, err)
		}
	}

	for _, value := range []string{
		"https://example.com:",
		"https://example.com:/api",
		"https://[::1]:",
		"https://example.com:0",
		"https://example.com:65536",
		"https://example.com:99999",
		"https://example.com:99999999999999999999",
		"https://example.com:-1",
		"https://example.com:+80",
		"https://example.com:http",
		"https://example.com:8o80",
		"http://127.0.0.1:0",
		"http://127.0.0.1:65536",
		"http://[::1]:99999",
	} {
		if _, err := URL(value); err == nil {
			t.Errorf("accepted invalid endpoint %s", value)
		}
	}
}
