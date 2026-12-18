package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"alloy/server"
	"alloy/service"
)

func TestIsolatedClient(t *testing.T) {
	if os.Getenv("ALLOY_TEST_DOCKER") != "1" {
		t.Skip("set ALLOY_TEST_DOCKER=1 to run Docker isolation checks")
	}

	runIsolatedClient(t, server.New())
}

// Pass a configured, unstarted server to exercise the same boundary with local discovery enabled.
func runIsolatedClient(t *testing.T, srv *server.Server) {
	image := buildConsumer(t)
	key, owner, short, long := rand.Text(), rand.Text()+rand.Text(), rand.Text()+rand.Text(), rand.Text()+rand.Text()
	secrets := []string{key, owner, short, long}
	t.Setenv("ISOLATED_UPSTREAM_KEY", key)

	var calls atomic.Int32

	for _, name := range []string{"reports", "private"} {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)

			if name != "reports" || r.URL.Path != "/daily" || r.Header.Get("X-Key") != key || r.Header.Get("Authorization") != "" {
				t.Error("unexpected upstream access")
			}

			_, _ = io.WriteString(w, "daily report")
		}))
		t.Cleanup(upstream.Close)
		check(t, srv.AddHTTP(name, service.HTTP{
			BaseURL: upstream.URL,
			Auth:    service.APIKey{Header: "X-Key", Source: service.Environment("ISOLATED_UPSTREAM_KEY")},
		}))
	}

	check(t, srv.SetEventStorePath(filepath.Join(t.TempDir(), "events.db")))

	expiry := time.Now().Add(8 * time.Second)
	register := func(name, token, resource string, until time.Time) {
		check(t, srv.AddClient(name, server.Client{
			Token: token, ExpiresAt: until,
			HTTP:   []string{resource},
			Events: server.EventGrants{Publish: []string{resource + ".read"}},
		}))
	}
	register(label, owner, "private", time.Now().Add(time.Minute))
	register("expiring", short, "reports", expiry)
	register("revocable", long, "reports", time.Now().Add(time.Minute))

	endpoint := startServer(t, srv)

	run := func(id, want string, count int32) {
		t.Helper()

		if docker(t, secrets, "start", "-a", id) != want {
			t.Fatalf("expected %s access", want)
		}

		if got := calls.Load(); got != count {
			t.Fatalf("upstream calls: got %d, want %d", got, count)
		}
	}
	expiring := createConsumer(t, image, endpoint, short, secrets)
	run(expiring, "scoped", 1)

	revocable := createConsumer(t, image, endpoint, long, secrets)
	run(revocable, "scoped", 2)

	if !srv.RevokeClient("revocable") {
		t.Fatal("missing revocable client")
	}

	run(revocable, "inactive", 2)
	time.Sleep(time.Until(expiry))
	run(expiring, "inactive", 2)
}

func startServer(t *testing.T, srv *server.Server) string {
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() {
		defer close(done)

		done <- srv.Run(ctx)
	}()

	t.Cleanup(func() {
		cancel()

		if err := <-done; err != nil {
			t.Error(err)
		}
	})

	select {
	case <-srv.Ready():
	case err := <-done:
		t.Fatalf("startup: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("server startup timed out")
	}

	host, port, err := net.SplitHostPort(srv.Addr())
	check(t, err)

	if !net.ParseIP(host).IsLoopback() {
		t.Fatal("expected loopback listener")
	}

	return "http://host.docker.internal:" + port
}

func buildConsumer(t *testing.T) string {
	dir := t.TempDir()
	arch := docker(t, nil, "version", "--format", "{{.Server.Arch}}")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-o", filepath.Join(dir, "consumer"), ".")

	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+arch)
	cmd.Stderr = os.Stderr
	check(t, cmd.Run())
	check(t, os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\nCOPY consumer /consumer\nENTRYPOINT [\"/consumer\"]\n"), 0600))

	image := "alloy-isolated:" + strings.ToLower(rand.Text())
	docker(t, nil, "build", "-q", "-t", image, dir)
	t.Cleanup(func() { cleanupDocker(t, "image", "rm", image) })

	return image
}

func createConsumer(t *testing.T, image, endpoint, token string, secrets []string) string {
	home, err := os.UserHomeDir()
	check(t, err)

	cache := filepath.Join(home, ".cache")
	check(t, os.MkdirAll(cache, 0700))
	dir, err := os.MkdirTemp(cache, "alloy-isolated-")
	check(t, err)
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Error(err)
		}
	})

	path := filepath.Join(dir, "token")
	// Container UID differs from the host UID. Only the owner can traverse dir.
	check(t, os.WriteFile(path, []byte(token), 0600))
	check(t, os.Chmod(path, 0444))
	id := docker(t, secrets, "create",
		"--user", "65534:65534", "--read-only", "--cap-drop=ALL",
		"--security-opt=no-new-privileges", "--network=bridge",
		"--mount", "type=bind,src="+path+",dst="+secretPath+",readonly",
		image, endpoint,
	)
	t.Cleanup(func() { cleanupDocker(t, "rm", "-f", id) })

	var state struct {
		Config     struct{ Env []string }
		HostConfig struct {
			Privileged, ReadonlyRootfs bool
			NetworkMode                string
		}
		Mounts []struct {
			Type, Source, Destination string
			RW                        bool
		}
	}
	check(t, json.Unmarshal([]byte(docker(t, secrets, "inspect", "--format", "{{json .}}", id)), &state))

	if state.HostConfig.Privileged || !state.HostConfig.ReadonlyRootfs || state.HostConfig.NetworkMode != "bridge" || len(state.Mounts) != 1 {
		t.Fatal("unexpected container isolation settings")
	}

	for _, env := range state.Config.Env {
		if !strings.HasPrefix(env, "PATH=") {
			t.Fatal("unexpected container environment; disable Docker proxy injection")
		}
	}

	mount := state.Mounts[0]
	if mount.Type != "bind" || mount.Source != path || mount.Destination != secretPath || mount.RW {
		t.Fatal("unexpected secret mount")
	}

	return id
}

func docker(t *testing.T, secrets []string, args ...string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()

	text := strings.TrimSpace(string(out))
	for _, secret := range secrets {
		if strings.Contains(text, secret) {
			t.Fatalf("docker %s exposed a credential", args[0])
		}
	}

	if err != nil {
		t.Fatalf("docker %s: %v: %s", args[0], err, text)
	}

	return text
}

func cleanupDocker(t *testing.T, args ...string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := exec.CommandContext(ctx, "docker", args...).Run(); err != nil {
		t.Errorf("docker cleanup: %v", err)
	}
}

func check(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}
