package server_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"alloy/server"
)

func TestClientRedactsCredentials(t *testing.T) {
	const secret = "redaction-test-client-token-0123456789abcdef"

	client := server.Client{Token: secret, Providers: []string{"openai"}, MCP: []string{"notion"}}
	for _, format := range []string{"%s", "%v", "%+v", "%#v"} {
		formatted := fmt.Sprintf(format, client)
		if strings.Contains(formatted, secret) || !strings.Contains(formatted, "redacted") {
			t.Fatal("formatting did not redact credentials")
		}
	}

	encoded, err := json.Marshal(client)
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(encoded), secret) {
		t.Fatal("JSON exposed credentials")
	}
}
