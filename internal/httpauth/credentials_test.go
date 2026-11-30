package httpauth

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCredentialValidation(t *testing.T) {
	for _, value := range []string{"", "has space", "has\ttab", "bad\r\nheader", "bad\x00key", "nonascii-🙂"} {
		err := ValidateToken(value)
		if err == nil {
			t.Fatalf("invalid credential accepted: %q", value)
		}

		if value != "" && strings.Contains(err.Error(), value) {
			t.Fatal("validation exposed the credential")
		}
	}

	if err := ValidateToken("printable-token_0123!~"); err != nil {
		t.Fatal(err)
	}

	if !errors.Is(ValidateToken(""), ErrEmptyCredential) || !errors.Is(ValidateToken("bad key"), ErrInvalidCredential) {
		t.Fatal("validation categories changed")
	}
}

func TestBearerTokenReplacesCallerAuthority(t *testing.T) {
	auth, err := BearerToken("server-token")
	if err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest("POST", "/", nil)
	r.Header.Add("Authorization", "Bearer caller-one")
	r.Header.Add("Authorization", "Bearer caller-two")

	if err := auth(r); err != nil {
		t.Fatal(err)
	}

	if values := r.Header.Values("Authorization"); len(values) != 1 || values[0] != "Bearer server-token" {
		t.Fatal("caller authority was not replaced")
	}

	if auth, err := BearerToken("bad token"); err == nil || auth != nil {
		t.Fatal("invalid bearer token produced a callback")
	}
}

func TestAPIKeyValidationAndReplacement(t *testing.T) {
	for _, header := range []string{"", "bad header", "bad:header", "bad\r\nheader", "clé"} {
		if auth, err := APIKey(header, "server-key"); err == nil || auth != nil {
			t.Fatal("invalid credential header accepted")
		}
	}

	for _, key := range []string{"", "bad key", "bad\nkey", "bad\x00key", "nonascii-🙂"} {
		if auth, err := APIKey("X-Key", key); err == nil || auth != nil {
			t.Fatal("invalid API key accepted")
		}
	}

	auth, err := APIKey("x-key", "server-key")
	if err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Add("X-Key", "caller-one")
	r.Header.Add("X-Key", "caller-two")

	if err := auth(r); err != nil {
		t.Fatal(err)
	}

	if values := r.Header.Values("X-Key"); len(values) != 1 || values[0] != "server-key" {
		t.Fatal("caller key was not replaced")
	}
}
