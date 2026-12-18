package http

import (
	"net/http"
	"testing"
)

func TestForwardingHeadersUseOnePolicy(t *testing.T) {
	for _, name := range []string{
		"fOrWaRdEd", "Via", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto",
		"x-FoRwArDeD-PoRt", "X-Forwarded-Server", "x-original-forwarded-for", "X-Original-Host",
		"x-rEaL-iP", "Client-IP", "True-Client-IP", "CF-Connecting-IP",
	} {
		t.Run(name, func(t *testing.T) {
			// Use raw keys to ensure stripping does not rely on canonical map storage.
			headers := http.Header{name: {"caller-value"}, "X-Request-Id": {"preserve"}}
			StripCallerAuthority(headers)

			if len(headers) != 1 || headers.Get("X-Request-Id") != "preserve" {
				t.Fatal("caller stripping did not remove only forwarding identity")
			}

			if err := ValidateCredentialHeader(name); err == nil {
				t.Fatal("credential can occupy forwarding metadata")
			}

			if _, err := CompilePolicy(RequestPolicy{SetHeaders: map[string]string{name: "fixed"}}, ""); err == nil {
				t.Fatal("static policy can set forwarding metadata")
			}

			if _, err := CompilePolicy(RequestPolicy{StripHeaders: []string{name}}, ""); err != nil {
				t.Fatalf("static policy cannot strip forwarding metadata: %v", err)
			}
		})
	}
}
