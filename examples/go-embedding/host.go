package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"alloy/harness"
	"alloy/mcp"
	"alloy/provider"
	"alloy/server"
	"alloy/service"
)

const (
	authProfile = "briefing-upstream"
	demoKey     = "synthetic-briefing-key"
)

func host(ctx context.Context, command, endpoint string) error {
	root := os.Getenv("ALLOY_HOME")
	if !filepath.IsAbs(root) {
		return errors.New("set ALLOY_HOME to a private absolute directory for this demo")
	}

	srv, err := newHost(strings.TrimRight(endpoint, "/"), filepath.Join(root, "briefing-demo"))
	if err != nil {
		return err
	}

	switch command {
	case "status":
		status, err := srv.AuthStatus(ctx, authProfile)
		if err != nil {
			return err
		}

		fmt.Println(status.State)

		return nil
	case "setup":
		return srv.LoginAuth(ctx, service.LoginOptions{
			// A real embedding application can supply an operator-controlled
			// prompt or provisioner here. This value is public fixture data.
			ReadSecret: func(context.Context) (string, error) { return demoKey, nil },
		}, authProfile)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan error, 1)

	go func() {
		done <- srv.Run(runCtx)
	}()

	select {
	case err := <-done:
		return err
	case <-srv.Ready():
		fmt.Println("ready")
	}

	return <-done
}

func newHost(endpoint, demoDir string) (*server.Server, error) {
	srv := server.New(server.WithName(serverName), server.WithAccess(server.SameUser()),
		server.WithAuthDriver("briefing-key", func(config service.DriverConfig) (service.Driver, error) {
			return demoDriver{directory: demoDir, endpoint: config.Endpoint}, nil
		}),
	)
	if err := srv.AddAuth(authProfile, service.Custom{Driver: "briefing-key"}); err != nil {
		return nil, err
	}

	// Both clients share exactly the same approved endpoint and driver.
	connection := service.HTTP{BaseURL: endpoint, Auth: service.Use(authProfile)}
	if err := srv.AddHTTP("reports", connection); err != nil {
		return nil, err
	}

	if err := srv.AddProvider("summarizer", provider.Config{HTTP: connection}); err != nil {
		return nil, err
	}

	if err := srv.AddMCP("notes", mcp.Config{URL: endpoint + "/mcp", Auth: service.NoAuth{}}); err != nil {
		return nil, err
	}

	if err := srv.AddHarnessProfile("briefing", harness.Profile{
		Provider: "summarizer",
		MCP:      []string{"notes"},
		OpenCode: &harness.OpenCodeOptions{Model: "briefing-demo", API: harness.OpenAIResponses},
	}); err != nil {
		return nil, err
	}

	return srv, nil
}

// demoDriver simulates a trusted external credential backend without requiring
// a platform keyring. Its record holds only a public fixture key and its bound
// endpoint. Real drivers should use config.Store or an external secret manager.
type demoDriver struct {
	directory string
	endpoint  string
}

func (d demoDriver) Inspect(ctx context.Context) (service.Status, error) {
	state := "ready"
	if _, err := d.load(ctx); errors.Is(err, service.ErrSetupRequired) {
		state = "setup_required"
	} else if err != nil {
		return service.Status{}, err
	}

	return service.Status{State: state, Setup: service.Setup{Method: "briefing-key"}}, nil
}

func (d demoDriver) Login(ctx context.Context, options service.LoginOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if options.ReadSecret == nil {
		return service.ErrSetupRequired
	}

	key, err := options.ReadSecret(ctx)
	if err != nil {
		return err
	}

	if key != demoKey {
		return service.ErrSetupRequired
	}

	if err := os.MkdirAll(d.directory, 0700); err != nil {
		return err
	}

	file, err := os.CreateTemp(d.directory, "setup-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())

	_, writeErr := fmt.Fprintf(file, "%s\n%s\n", d.endpoint, key)
	if err := errors.Join(writeErr, file.Close(), ctx.Err()); err != nil {
		return err
	}

	// Publish atomically so an inspector or request never reads a partial record.
	return os.Rename(file.Name(), filepath.Join(d.directory, "credential"))
}

func (d demoDriver) Authenticate(request *http.Request) error {
	key, err := d.load(request.Context())
	if err != nil {
		return err
	}

	request.Header.Set("Authorization", "Bearer "+key)

	return nil
}

func (d demoDriver) load(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	data, err := os.ReadFile(filepath.Join(d.directory, "credential"))
	if errors.Is(err, os.ErrNotExist) {
		return "", service.ErrSetupRequired
	}

	if err != nil {
		return "", err
	}

	endpoint, value, ok := strings.Cut(string(data), "\n")

	key := strings.TrimSuffix(value, "\n")
	if !ok || endpoint != d.endpoint || key != demoKey {
		return "", service.ErrSetupRequired
	}

	return key, nil
}
