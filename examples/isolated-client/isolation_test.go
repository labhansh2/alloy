package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"alloy/internal/localstate"
	"alloy/node"
	"alloy/server"
	"alloy/service"
)

func TestIsolatedClient(t *testing.T) {
	if os.Getenv("ALLOY_TEST_DOCKER") != "1" {
		t.Skip("set ALLOY_TEST_DOCKER=1 to run Docker isolation checks")
	}

	runIsolatedClient(t, server.New(), "")
}

func TestIsolatedClientWithSameUserAccess(t *testing.T) {
	if os.Getenv("ALLOY_TEST_DOCKER") != "1" {
		t.Skip("set ALLOY_TEST_DOCKER=1 to run Docker isolation checks")
	}

	const alias = "isolated"

	t.Setenv("ALLOY_HOME", filepath.Join(t.TempDir(), ".alloy"))

	// Keep the real home for Docker's config and VM bind mounts. Only this
	// server's randomly named metadata directory touches user config.
	namespace := "isolated-" + strings.ToLower(rand.Text())
	state, err := localstate.BindStorage(t.Context(), alias, namespace)
	check(t, err)
	t.Cleanup(func() { check(t, os.RemoveAll(state)) })

	srv := server.New(server.WithName(alias), server.WithStorageNamespace(namespace), server.WithAccess(server.SameUser()))
	runIsolatedClient(t, srv, alias)
}

// Exercise the same container against either an explicit-only or a same-user server.
func runIsolatedClient(t *testing.T, srv *server.Server, alias string) {
	image := buildConsumer(t)
	key, owner, short, long := rand.Text(), rand.Text()+rand.Text(), rand.Text()+rand.Text(), rand.Text()+rand.Text()
	secrets := []string{key, owner, short, long}
	t.Setenv("ISOLATED_UPSTREAM_KEY", key)

	var reportCalls, privateCalls atomic.Int32

	for name, body := range map[string]string{"reports": "daily report", "private": "daily private"} {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/daily" || r.Header.Get("X-Key") != key || r.Header.Get("Authorization") != "" {
				t.Error("unexpected upstream access")
			}

			switch name {
			case "reports":
				// Run the broad host operation while the first scoped
				// container request is still in flight.
				if reportCalls.Add(1) == 1 && alias != "" {
					if err := checkSameUserClient(r.Context(), srv, alias, long); err != nil {
						t.Error(err)
						http.Error(w, "host discovery check failed", http.StatusBadGateway)

						return
					}
				}
			case "private":
				privateCalls.Add(1)
			}

			_, _ = io.WriteString(w, body)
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

	network := startServer(t, srv)

	run := func(id, want string, count int32) {
		t.Helper()

		if docker(t, secrets, "start", "-a", id) != want {
			t.Fatalf("expected %s access", want)
		}

		if got := reportCalls.Load(); got != count {
			t.Fatalf("upstream calls: got %d, want %d", got, count)
		}
	}
	expiring := createConsumer(t, image, network, short, secrets)
	run(expiring, "scoped", 1)

	revocable := createConsumer(t, image, network, long, secrets)
	run(revocable, "scoped", 2)

	if !srv.RevokeClient("revocable") {
		t.Fatal("missing revocable client")
	}

	run(revocable, "inactive", 2)
	time.Sleep(time.Until(expiry))
	run(expiring, "inactive", 2)

	var wantPrivate int32

	if alias != "" {
		check(t, checkSameUserClient(t.Context(), srv, alias, long))

		wantPrivate = 2
	}

	if got := privateCalls.Load(); got != wantPrivate {
		t.Fatalf("private upstream calls: got %d, want %d", got, wantPrivate)
	}
}

func checkSameUserClient(ctx context.Context, srv *server.Server, alias, token string) error {
	// The container uses the same display label; discovery, not the label,
	// gives this host client broad authority.
	n, err := node.New(node.Config{Name: label, ServerName: alias})
	if err != nil {
		return err
	}

	private, err := n.HTTP(ctx, "private")
	if err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, private.BaseURL()+"daily", nil)
	if err != nil {
		return err
	}

	resp, err := private.HTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	if resp.StatusCode != http.StatusOK || string(body) != "daily private" {
		return errors.New("named host client could not reach the private upstream")
	}

	if _, err := n.Publish(ctx, "private.read", true); err != nil {
		return err
	}

	// This process can see the live local binding. Explicit configuration
	// must preserve the scoped decision even here.
	for _, explicit := range []string{token, token + "x", ""} {
		client, err := node.New(node.Config{Name: label, ServerURL: "http://" + srv.Addr(), ClientToken: explicit})
		if err != nil {
			return err
		}

		if _, err := client.HTTP(ctx, "private"); err == nil {
			return errors.New("explicit client resolved private access through local discovery")
		}
	}

	return nil
}

func startServer(t *testing.T, srv *server.Server) consumerNetwork {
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

	return testNetwork(t, srv.Addr(), port)
}

// Linux bridge containers cannot reach the host loopback address. Give only
// the test network a temporary route to this fixture's fixed loopback port.
type consumerNetwork struct {
	name, gateway, endpoint string
}

func testNetwork(t *testing.T, addr, port string) consumerNetwork {
	t.Helper()

	if runtime.GOOS != "linux" {
		return consumerNetwork{name: "bridge", endpoint: "http://host.docker.internal:" + port}
	}

	name := "alloy-isolated-" + strings.ToLower(rand.Text())
	docker(t, nil, "network", "create", "--driver=bridge", "--internal", name)
	t.Cleanup(func() { cleanupDocker(t, "network", "rm", name) })

	ip := docker(t, nil, "network", "inspect", "--format", "{{(index .IPAM.Config 0).Gateway}}", name)
	if gateway := net.ParseIP(ip); gateway.To4() == nil || !gateway.IsPrivate() {
		t.Fatal("expected a private Docker bridge gateway")
	}

	listener, err := net.Listen("tcp4", net.JoinHostPort(ip, "0"))
	check(t, err)

	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: addr})
	proxy.Transport = &http.Transport{DisableKeepAlives: true}
	relay := &http.Server{Handler: proxy, ReadHeaderTimeout: 5 * time.Second}
	done := make(chan error, 1)

	go func() { done <- relay.Serve(listener) }()

	t.Cleanup(func() {
		check(t, relay.Close())

		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	})

	_, port, err = net.SplitHostPort(listener.Addr().String())
	check(t, err)

	return consumerNetwork{name: name, gateway: ip, endpoint: "http://host.docker.internal:" + port}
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

func createConsumer(t *testing.T, image string, network consumerNetwork, token string, secrets []string) string {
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

	args := []string{"create",
		"--user", "65534:65534", "--read-only", "--cap-drop=ALL",
		"--security-opt=no-new-privileges", "--network=" + network.name,
		"--mount", "type=bind,src=" + path + ",dst=" + secretPath + ",readonly",
	}
	if network.gateway != "" {
		args = append(args, "--add-host=host.docker.internal:"+network.gateway)
	}

	id := docker(t, secrets, append(args, image, network.endpoint)...)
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

	if state.HostConfig.Privileged || !state.HostConfig.ReadonlyRootfs || state.HostConfig.NetworkMode != network.name || len(state.Mounts) != 1 {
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
