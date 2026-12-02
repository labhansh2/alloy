package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNodeRunPortableBinding(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "teralith")
	command(t, "create", "--name", "electrum")

	project := filepath.Join(filepath.Dir(root), "portable")
	existingNode(t, project, "worker")

	manifest := "name: worker\nrun:\n  command: [sh, -c, 'printf \"%s\\n\" \"$ALLOY_SERVER_NAME\" \"$PWD\"; printf stderr >&2']\n"
	if err := os.WriteFile(filepath.Join(project, "node.yaml"), []byte(manifest), 0644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("ALLOY_SERVER_NAME", "wrong-server")

	for _, server := range []string{"teralith", "electrum"} {
		command(t, server, "node", "add", project)
		output := command(t, server, "node", "run", "worker")

		canonical, err := filepath.EvalSymlinks(project)
		if err != nil {
			t.Fatal(err)
		}

		if !strings.Contains(output, server+"\n") || !strings.Contains(output, canonical) || !strings.Contains(output, "stderr") {
			t.Fatal(output)
		}
	}

	if content, err := os.ReadFile(filepath.Join(project, "node.yaml")); err != nil || string(content) != manifest {
		t.Fatal("run modified portable metadata")
	}

	if err := Run(t.Context(), []string{"teralith", "node", "run", "worker", "--json"}, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("run accepted --json")
	}

	command(t, "teralith", "stop")

	if err := Run(t.Context(), []string{"teralith", "node", "run", "worker"}, nil, &bytes.Buffer{}); err == nil {
		t.Fatal("run accepted stopped server")
	}
}

func TestNodeRunValidationAndExit(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "teralith")

	project := filepath.Join(filepath.Dir(root), "worker")
	existingNode(t, project, "worker")
	command(t, "teralith", "node", "add", project)

	for _, manifest := range []string{
		"name: worker\n",
		"name: renamed\nrun: {command: [echo, no]}\n",
		"name: worker\nrun: {command: [missing-alloy-executable]}\n",
		"name: worker\nrun: {command: [sh, -c, 'exit 7']}\n",
	} {
		if err := os.WriteFile(filepath.Join(project, "node.yaml"), []byte(manifest), 0644); err != nil {
			t.Fatal(err)
		}

		err := Run(t.Context(), []string{"teralith", "node", "run", "worker"}, nil, &bytes.Buffer{})
		if err == nil {
			t.Fatal("accepted invalid/failed launch", manifest)
		}

		if strings.Contains(manifest, "exit 7") {
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 7 {
				t.Fatal(err)
			}
		}
	}
}

func TestForegroundCancellation(t *testing.T) {
	if err := supportedOS(); err != nil {
		t.Skip(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()

	err := runForeground(ctx, exec.Command("sh", "-c", "sleep 30 & wait"))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}

	if time.Since(start) > 7*time.Second {
		t.Fatal("cancellation did not terminate process group")
	}
}

func TestNodeRunPassesLiteralArguments(t *testing.T) {
	root := testHome(t)
	command(t, "create", "--name", "teralith")

	project := filepath.Join(filepath.Dir(root), "worker")
	existingNode(t, project, "worker")

	manifest := "name: worker\nrun: {command: [printf, '%s', '$ALLOY_SERVER_NAME; touch unexpected']}\n"
	if err := os.WriteFile(filepath.Join(project, "node.yaml"), []byte(manifest), 0644); err != nil {
		t.Fatal(err)
	}

	command(t, "teralith", "node", "add", project)

	if got := command(t, "teralith", "node", "run", "worker"); got != "$ALLOY_SERVER_NAME; touch unexpected" {
		t.Fatal(got)
	}

	if _, err := os.Stat(filepath.Join(project, "unexpected")); !os.IsNotExist(err) {
		t.Fatal("interpreted shell syntax")
	}
}
