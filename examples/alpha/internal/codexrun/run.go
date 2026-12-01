// Package codexrun invokes the alpha Codex SDK runner with a resolved profile.
package codexrun

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"alloy/harness"
)

type outputEvent struct {
	Type   string `json:"type"`
	Text   string `json:"text"`
	Server string `json:"server"`
	Tool   string `json:"tool"`
	Status string `json:"status"`
}

func Run(ctx context.Context, script string, resolved harness.Connection, prompt string, stderr io.Writer) (string, error) {
	if resolved.Profile.Codex == nil {
		return "", errors.New("a Codex harness profile is required")
	}

	mcpURLs := make(map[string]string, len(resolved.MCP))
	for name, connection := range resolved.MCP {
		mcpURLs[name] = connection.URL()
	}

	settings, err := json.Marshal(struct {
		ProviderURL string                `json:"providerURL"`
		Token       string                `json:"token"`
		MCP         map[string]string     `json:"mcp"`
		Codex       *harness.CodexOptions `json:"codex"`
		Prompt      string                `json:"prompt"`
	}{
		ProviderURL: resolved.Provider.BaseURL(),
		Token:       resolved.Provider.Token(),
		MCP:         mcpURLs,
		Codex:       resolved.Profile.Codex,
		Prompt:      prompt,
	})
	if err != nil {
		return "", err
	}

	// Pass credentials and prompts over stdin, not command arguments.
	cmd := exec.CommandContext(ctx, "node", script)
	cmd.Stdin = bytes.NewReader(settings)
	cmd.WaitDelay = 5 * time.Second

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}

	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return "", err
	}

	if err := cmd.Start(); err != nil {
		return "", err
	}

	streamDone := make(chan error, 1)

	go func() {
		streamDone <- printEvents(stderrPipe, stderr)
	}()

	response, readErr := io.ReadAll(stdout)
	waitErr := cmd.Wait()
	streamErr := <-streamDone

	if readErr != nil {
		return "", readErr
	}

	if streamErr != nil {
		return "", streamErr
	}

	if waitErr != nil {
		return "", waitErr
	}

	return strings.TrimSpace(string(response)), nil
}

func printEvents(source io.Reader, output io.Writer) error {
	scanner := bufio.NewScanner(source)
	scanner.Buffer(make([]byte, 4096), 1<<20)

	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "ALLOY_EVENT:") {
			_, _ = fmt.Fprintln(output, line)
			continue
		}

		var event outputEvent
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "ALLOY_EVENT:")), &event); err != nil {
			return err
		}

		switch event.Type {
		case "text":
			_, _ = fmt.Fprint(output, event.Text)
		case "tool":
			_, _ = fmt.Fprintf(output, "\n[codex] %s.%s (%s)\n", event.Server, event.Tool, event.Status)
		}
	}

	if err := scanner.Err(); err != nil {
		return err
	}

	_, _ = fmt.Fprintln(output)

	return nil
}
