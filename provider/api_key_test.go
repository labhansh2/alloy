package provider

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAPIKey(t *testing.T) {
	auth, err := APIKey("x-custom-key", "server-key")
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest("GET", "/", nil)
	request.Header.Add("X-Custom-Key", "caller-key")
	request.Header.Add("X-Custom-Key", "another-caller-key")

	if err := auth(request); err != nil {
		t.Fatal(err)
	}

	if values := request.Header.Values("X-Custom-Key"); len(values) != 1 || values[0] != "server-key" {
		t.Fatal("server key did not replace caller values")
	}
}

func TestAPIKeyValidation(t *testing.T) {
	for _, header := range []string{"", "bad header", "bad:header", "bad\r\nheader", "clé"} {
		if _, err := APIKey(header, "secret-key"); err == nil || strings.Contains(err.Error(), "secret-key") {
			t.Error("invalid header accepted or error exposed credential")
		}
	}

	for _, key := range []string{"", "bad key", "bad\nkey", "bad\x00key", "nonascii-🙂"} {
		if _, err := APIKey("X-Api-Key", key); err == nil {
			t.Error("invalid key accepted")
		}
	}
}

func TestAPIKeySetupMessagesRemainCompatible(t *testing.T) {
	for _, test := range []struct{ header, key, message string }{
		{"", "key", "provider API key header must be nonempty"},
		{"bad header", "key", "invalid provider API key header"},
		{"X-Key", "", "provider API key must be nonempty"},
		{"X-Key", "bad key", "invalid provider API key"},
	} {
		_, err := APIKey(test.header, test.key)
		if err == nil || err.Error() != test.message {
			t.Errorf("setup error = %v, want %q", err, test.message)
		}
	}
}
