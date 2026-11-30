package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"alloy/provider"
	"alloy/provider/openai"
)

func TestNativeHostedMCPRequest(t *testing.T) {
	requests := 0

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++

		var body struct {
			Stream bool
			Tools  []struct {
				Type            string
				ServerURL       string `json:"server_url"`
				Authorization   string
				RequireApproval string `json:"require_approval"`
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}

		if len(body.Tools) != 1 || body.Tools[0].Type != "mcp" || body.Tools[0].ServerURL != "https://example.com/mcp" || body.Tools[0].Authorization != "alloy-mcp-token" || body.Tools[0].RequireApproval != "never" {
			t.Error("native MCP URL/authentication settings were not forwarded")
		}

		if body.Stream || r.Header.Get("Authorization") != "Bearer alloy-provider-token" {
			t.Error("incorrect native API connection")
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"id":"resp_test","status":"completed","output":[{"type":"mcp_call","name":"notion-fetch","output":"metadata"},{"type":"message","content":[{"type":"output_text","text":"It is a database."}]}]}`)
	}))
	defer remote.Close()

	response, err := callOpenAI(context.Background(), openai.Client(provider.NewConnection(remote.URL+"/", "alloy-provider-token")), "https://example.com/mcp", "alloy-mcp-token")
	if err != nil {
		t.Fatal(err)
	}

	if requests != 1 || response.OutputText() != "It is a database." || response.Output[0].Type != "mcp_call" {
		t.Fatal("unexpected native hosted MCP result")
	}
}
