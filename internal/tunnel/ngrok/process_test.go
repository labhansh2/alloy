package ngrok

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func helperConfig(t *testing.T, mode string) (Config, **exec.Cmd, *os.File) {
	t.Helper()

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = reader.Close(); _ = writer.Close() })

	var command *exec.Cmd

	return Config{StartupTimeout: time.Second, command: func(ctx context.Context, executable string, args ...string) *exec.Cmd {
		command = exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestNgrokHelperProcess$", "--"}, args...)...)
		command.Env = append(os.Environ(), "ALLOY_NGROK_HELPER="+mode)
		command.Stdin = reader

		return command
	}}, &command, writer
}

func TestNgrokHelperProcess(t *testing.T) {
	mode := os.Getenv("ALLOY_NGROK_HELPER")
	if mode == "" {
		return
	}

	args := os.Args[slices.Index(os.Args, "--")+1:]
	if len(args) != 6 || args[0] != "http" || args[2] != "--log=stdout" || args[3] != "--log-format=json" || args[4] != "--log-level=info" || args[5] != "--inspect=false" {
		os.Exit(8)
	}

	if mode == "failure" {
		_, _ = fmt.Fprintln(os.Stderr, "secret-provider-error")

		fmt.Println(`{"msg":"secret-provider-error"}`)
		os.Exit(7)
	}

	if mode == "oversized" {
		fmt.Println(strings.Repeat("x", (1<<20)+1))

		_, _ = io.Copy(io.Discard, os.Stdin)

		os.Exit(0)
	}

	if mode != "no-url" {
		origin, target := "https://alloy.example.test", args[1]
		if mode == "insecure" {
			origin = "http://alloy.example.test"
		}

		if mode == "wrong-target" {
			target = "http://127.0.0.1:2"
		}

		fmt.Println("not json")
		fmt.Println(`{"msg":"starting agent"}`)
		fmt.Printf("{\"msg\":\"started tunnel\",\"url\":%q,\"addr\":%q}\n", origin, target)
	}

	var action string

	_, _ = fmt.Fscanln(os.Stdin, &action)
	if action == "crash" {
		os.Exit(9)
	}

	os.Exit(0)
}

func TestStartupAndConcurrentCloseJoinProcess(t *testing.T) {
	config, command, _ := helperConfig(t, "ready")

	session, err := Open(context.Background(), "http://127.0.0.1:12345", config)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = session.Close() })

	if session.URL() != "https://alloy.example.test" {
		t.Fatal("incorrect public URL")
	}

	var group sync.WaitGroup
	for range 5 {
		group.Go(func() {
			if err := session.Close(); err != nil {
				t.Error(err)
			}
		})
	}

	group.Wait()

	if err := session.Wait(); err != nil {
		t.Fatal(err)
	}

	if (*command).ProcessState == nil {
		t.Fatal("Close did not reap the tunnel process")
	}
}

func TestUnexpectedExitIsReported(t *testing.T) {
	config, _, writer := helperConfig(t, "ready")

	session, err := Open(context.Background(), "http://127.0.0.1:12345", config)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = session.Close() })

	_, _ = fmt.Fprintln(writer, "crash")

	if err := session.Wait(); err == nil {
		t.Fatal("unexpected tunnel exit was ignored")
	}
}

func TestStartupFailuresStopProcessWithoutExposingDiagnostics(t *testing.T) {
	for _, mode := range []string{"failure", "insecure", "wrong-target", "no-url", "oversized"} {
		t.Run(mode, func(t *testing.T) {
			config, command, _ := helperConfig(t, mode)
			config.StartupTimeout = 150 * time.Millisecond

			session, err := Open(context.Background(), "http://127.0.0.1:12345", config)
			if err == nil || session != nil {
				t.Fatal("invalid startup succeeded")
			}

			if strings.Contains(err.Error(), "secret-provider-error") {
				t.Fatal("raw provider diagnostics escaped")
			}

			if (*command).ProcessState == nil {
				t.Fatal("failed startup leaked a process")
			}
		})
	}
}

func TestCancellationDuringStartupAndAfterReady(t *testing.T) {
	for _, mode := range []string{"no-url", "ready"} {
		t.Run(mode, func(t *testing.T) {
			config, command, _ := helperConfig(t, mode)

			var (
				ctx    context.Context
				cancel context.CancelFunc
			)

			if mode == "no-url" {
				ctx, cancel = context.WithTimeout(context.Background(), 100*time.Millisecond)
			} else {
				ctx, cancel = context.WithCancel(context.Background())
			}

			defer cancel()

			session, err := Open(ctx, "http://127.0.0.1:12345", config)
			if mode == "no-url" {
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("startup cancellation: %v", err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}

				cancel()

				if err := session.Wait(); err != nil {
					t.Fatal(err)
				}

				_ = session.Close()
			}

			if (*command).ProcessState == nil {
				t.Fatal("cancellation did not join the process")
			}
		})
	}
}

func TestValidationAndMissingExecutable(t *testing.T) {
	for _, target := range []string{"https://127.0.0.1:80", "http://example.com:80", "http://localhost:80", "http://127.0.0.1", "http://127.0.0.1:0", "http://127.0.0.1:99999", "http://user@127.0.0.1:80", "http://127.0.0.1:80/path", "http://127.0.0.1:80?secret"} {
		if _, err := Open(context.Background(), target, Config{}); err == nil {
			t.Fatalf("invalid target accepted: %s", target)
		}
	}

	if _, err := Open(context.Background(), "http://127.0.0.1:80", Config{StartupTimeout: -1}); err == nil {
		t.Fatal("negative timeout accepted")
	}

	if _, err := Open(context.Background(), "http://127.0.0.1:80", Config{Executable: t.TempDir() + "/missing-ngrok"}); err == nil {
		t.Fatal("missing executable accepted")
	}
}
