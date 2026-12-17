package http_test

import (
	"net/http/httptest"
	"testing"

	auth "alloy/internal/http"
)

func TestRequestPolicyValidationAndOwnership(t *testing.T) {
	for _, name := range []string{"Authorization", "Host", "Cookie", "Content-Length", "Connection", "X-Forwarded-Host", "Sec-Fetch-Site", "X-Custom-Key", "Bad\r\nHeader"} {
		if _, err := auth.CompilePolicy(auth.RequestPolicy{SetHeaders: map[string]string{name: "value"}}, "X-Custom-Key"); err == nil {
			t.Errorf("accepted unsafe header %q", name)
		}
	}

	for _, value := range []string{"bad\nvalue", "bad\x00value", "bad\x7fvalue"} {
		if _, err := auth.CompilePolicy(auth.RequestPolicy{SetHeaders: map[string]string{"X-Feature": value}}, ""); err == nil {
			t.Error("accepted invalid header value")
		}
	}

	if _, err := auth.CompilePolicy(auth.RequestPolicy{SetHeaders: map[string]string{"x-feature": "a", "X-Feature": "b"}}, ""); err == nil {
		t.Fatal("accepted ambiguous headers")
	}

	input := auth.RequestPolicy{SetHeaders: map[string]string{"X-Feature": "original"}, StripQuery: []string{"key"}, StripHeaders: []string{"X-Caller"}}

	policy, err := auth.CompilePolicy(input, "Authorization")
	if err != nil {
		t.Fatal(err)
	}

	input.SetHeaders["X-Feature"], input.StripQuery[0], input.StripHeaders[0] = "changed", "other", "X-Other"
	r := httptest.NewRequest("GET", "https://example.com/data?key=caller&keep=yes", nil)
	r.Header.Set("X-Caller", "caller")

	if err := policy.Apply(r); err != nil {
		t.Fatal(err)
	}

	if r.URL.RawQuery != "keep=yes" || r.Header.Get("X-Caller") != "" || r.Header.Get("X-Feature") != "original" {
		t.Fatal("policy aliases declaration or failed to apply")
	}
}

func TestRequiredPolicySurvivesOverlay(t *testing.T) {
	policy, err := auth.MergePolicy(auth.RequestPolicy{StripQuery: []string{"key", "access_token"}, StripHeaders: []string{"X-Goog-User-Project"}, SetHeaders: map[string]string{"X-Version": "fixed"}}, auth.RequestPolicy{SetHeaders: map[string]string{"X-Feature": "on"}})
	if err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest("GET", "https://example.com?key=caller&access_token=caller", nil)
	r.Header.Set("X-Goog-User-Project", "caller")

	if err := policy.Apply(r); err != nil {
		t.Fatal(err)
	}

	if r.URL.RawQuery != "" || r.Header.Get("X-Goog-User-Project") != "" || r.Header.Get("X-Feature") != "on" {
		t.Fatal("overlay disabled required policy")
	}

	if _, err := auth.MergePolicy(policy, auth.RequestPolicy{SetHeaders: map[string]string{"X-Version": "changed"}}); err == nil {
		t.Fatal("required value overridden")
	}
}
