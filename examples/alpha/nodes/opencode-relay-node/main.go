// Command opencode-relay-node uses OpenCode V2 to discuss Notion with Codex.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"alloy/examples/alpha/internal/harnessrelay"
	"alloy/harness"
	"alloy/harness/opencode"
	"alloy/node"

	"github.com/joho/godotenv"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		return err
	}

	serverURL := flag.String("server", os.Getenv("ALLOY_SERVER_URL"), "local Alloy server URL")

	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	n, err := node.New(node.Config{
		Name: "opencode-relay-node", ServerURL: *serverURL, ClientToken: os.Getenv("ALLOY_CLIENT_TOKEN"),
	})
	if err != nil {
		return err
	}

	profile, err := n.HarnessProfile(ctx, harnessrelay.OpenCodeProfile)
	if err != nil {
		return err
	}

	config, err := opencode.Config(profile)
	if err != nil {
		return err
	}

	turn := func(ctx context.Context, prompt string) (string, error) {
		return runTurn(ctx, profile, config, prompt)
	}

	return harnessrelay.Run(ctx, n, harnessrelay.CodexMessage, harnessrelay.OpenCodeMessage, false, turn)
}

func runTurn(ctx context.Context, profile harness.Connection, config []byte, prompt string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	root, err := os.MkdirTemp("", "alloy-opencode-relay-")
	if err != nil {
		return "", err
	}

	defer os.RemoveAll(root)

	workspace := filepath.Join(root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		return "", err
	}

	if err := os.WriteFile(filepath.Join(workspace, "opencode.json"), config, 0600); err != nil {
		return "", err
	}

	cmd := exec.CommandContext(ctx, "opencode", "--standalone", "run",
		"--format", "json", "--model", "alloy/"+profile.Profile.OpenCode.Model, "--title", "Alloy General Notes")
	cmd.Dir = workspace
	cmd.Stdin = strings.NewReader(prompt)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + root,
		"USERPROFILE=" + root,
		"XDG_CONFIG_HOME=" + filepath.Join(root, "config"),
		"XDG_DATA_HOME=" + filepath.Join(root, "data"),
		"XDG_CACHE_HOME=" + filepath.Join(root, "cache"),
		"XDG_STATE_HOME=" + filepath.Join(root, "state"),
		opencode.TokenEnv + "=" + profile.Provider.Token(),
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}

	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start native OpenCode: %w", err)
	}

	decoder := json.NewDecoder(stdout)

	var replies []string

	for {
		var event struct {
			Type string `json:"type"`
			Part struct {
				Type  string `json:"type"`
				Text  string `json:"text"`
				Tool  string `json:"tool"`
				State struct {
					Status string `json:"status"`
				} `json:"state"`
			} `json:"part"`
			Error json.RawMessage `json:"error"`
		}

		err := decoder.Decode(&event)
		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()

			return "", errors.New("native OpenCode returned invalid output")
		}

		switch event.Type {
		case "text":
			replies = append(replies, event.Part.Text)
			_, _ = fmt.Print(event.Part.Text)
		case "tool_use", "tool_result":
			if event.Part.Tool != "" {
				_, _ = fmt.Fprintf(os.Stderr, "\n[opencode] %s (%s)\n", event.Part.Tool, event.Part.State.Status)
			}
		case "error":
			_, _ = fmt.Fprintf(os.Stderr, "\n[opencode] request failed: %s\n", event.Error)
			_ = cmd.Process.Kill()
			_ = cmd.Wait()

			return "", errors.New("native OpenCode turn failed")
		}
	}

	if err := cmd.Wait(); err != nil {
		return "", fmt.Errorf("run native OpenCode: %w", err)
	}

	_, _ = fmt.Fprintln(os.Stdout)

	return strings.TrimSpace(strings.Join(replies, "\n")), nil
}
