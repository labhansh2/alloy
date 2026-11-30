package node_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"alloy/node"
)

func TestNodeAndConfigRedactCredentials(t *testing.T) {
	const secret = "redaction-test-client-token-0123456789abcdef"

	config := node.Config{Name: "test", ServerURL: "http://127.0.0.1:8080", ClientToken: secret}

	n, err := node.New(config)
	if err != nil {
		t.Fatal(err)
	}

	for _, value := range []any{config, n} {
		for _, format := range []string{"%s", "%v", "%+v", "%#v"} {
			formatted := fmt.Sprintf(format, value)
			if strings.Contains(formatted, secret) || !strings.Contains(formatted, "redacted") {
				t.Fatal("formatting did not redact credentials")
			}
		}

		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}

		if strings.Contains(string(encoded), secret) {
			t.Fatal("JSON exposed credentials")
		}
	}
}
