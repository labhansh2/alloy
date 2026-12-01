package eventsetup

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"

	"alloy/examples/alpha/internal/harnessrelay"
	"alloy/harness"
	"alloy/server"
)

// AddRelay registers the two relay clients together and returns
// the server-owned log file, or nil when the relay is disabled.
func AddRelay(srv *server.Server, codexToken, openCodeToken, path string) (*os.File, error) {
	if codexToken == "" && openCodeToken == "" {
		return nil, nil
	}

	if codexToken == "" || openCodeToken == "" {
		return nil, errors.New("the harness relay requires both ALLOY_CODEX_RELAY_TOKEN and ALLOY_OPENCODE_RELAY_TOKEN")
	}

	const model = "gpt-6-luna"

	if err := srv.AddHarnessProfile(harnessrelay.CodexProfile, harness.Profile{
		Provider: "openai", MCP: []string{"notion"},
		Codex: &harness.CodexOptions{
			Model: model, SandboxMode: "read-only", ApprovalPolicy: "never",
			WebSearchMode: "disabled", DisableShell: true,
		},
	}); err != nil {
		return nil, err
	}

	if err := srv.AddHarnessProfile(harnessrelay.OpenCodeProfile, harness.Profile{
		Provider: "openai", MCP: []string{"notion"},
		OpenCode: &harness.OpenCodeOptions{Model: model, API: harness.OpenAIResponses},
	}); err != nil {
		return nil, err
	}

	if err := srv.AddClient("codex-relay-node", server.Client{
		Token: codexToken, Providers: []string{"openai"}, MCP: []string{"notion"}, HarnessProfiles: []string{harnessrelay.CodexProfile},
		Events: server.EventGrants{
			Publish: []string{harnessrelay.CodexMessage}, Subscribe: []string{harnessrelay.OpenCodeMessage},
		},
	}); err != nil {
		return nil, err
	}

	if err := srv.AddClient("opencode-relay-node", server.Client{
		Token: openCodeToken, Providers: []string{"openai"}, MCP: []string{"notion"}, HarnessProfiles: []string{harnessrelay.OpenCodeProfile},
		Events: server.EventGrants{
			Publish: []string{harnessrelay.OpenCodeMessage}, Subscribe: []string{harnessrelay.CodexMessage},
		},
	}); err != nil {
		return nil, err
	}

	if path == "" {
		path = "harness-events.jsonl"
	}

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return nil, fmt.Errorf("open harness event log: %w", err)
	}

	logger := slog.New(slog.NewJSONHandler(io.MultiWriter(file, os.Stderr), nil))
	if err := srv.SetEventLogger(logger, harnessrelay.CodexMessage, harnessrelay.OpenCodeMessage); err != nil {
		_ = file.Close()
		return nil, err
	}

	return file, nil
}
