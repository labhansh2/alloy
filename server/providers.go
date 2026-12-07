package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"

	"alloy/internal/nodesession"
	providerproxy "alloy/internal/provider/proxy"
	providerwire "alloy/internal/provider/wire"
	"alloy/mcp"
	"alloy/provider"
	"alloy/service"
)

type providerSetup struct {
	check func(context.Context) error
	login func(context.Context, provider.LoginOptions) error
}

// LoginOptions selects explicit integration setup. This alias preserves
// existing provider.LoginOptions callers while supporting MCP-only servers.
type LoginOptions = provider.LoginOptions

// AddProvider registers a fixed-upstream native HTTP connection before Run.
// Registration grants no client access. Provider credentials stay server-side.
func (s *Server) AddProvider(name string, config provider.Config) error {
	if err := nodesession.ValidateName(name); err != nil || name == "." || name == ".." {
		return errors.New("invalid provider name")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started || s.loggingIn {
		return errors.New("providers must be registered before Run")
	}

	if s.providers[name] != nil {
		return errors.New("provider already registered")
	}

	var (
		runtime *authRuntime
		authID  string
	)

	if config.Authentication != nil {
		if config.Auth != nil || config.CheckAuth != nil || config.Login != nil {
			return errors.New("declarative authentication cannot be combined with legacy callbacks")
		}

		var err error

		runtime, authID, err = s.compileAuthLocked("provider/"+name, config.BaseURL, config.Authentication, config.AuthPolicy)
		if err != nil {
			return err
		}

		config.Auth = runtime.driver.Authenticate
	}

	if prepare := config.PrepareRequest; prepare != nil && config.Auth != nil {
		authenticate := config.Auth
		config.Auth = func(r *http.Request) error { prepare(r); return authenticate(r) }
	}

	gateway, err := providerproxy.New(providerproxy.Config{
		BaseURL:         config.BaseURL,
		Auth:            config.Auth,
		Timeout:         config.Timeout,
		MaxRequestBytes: config.MaxRequestBytes,
	})
	if err != nil {
		return err
	}

	if s.providers == nil {
		s.providers = make(map[string]*providerproxy.Gateway)
	}

	s.providers[name] = gateway
	if runtime != nil {
		s.commitAuthLocked(authID, "provider/"+name, runtime)
	}

	if s.setups == nil {
		s.setups = make(map[string]providerSetup)
	}

	s.setups[name] = providerSetup{check: config.CheckAuth, login: config.Login}

	return nil
}

// Login runs registered provider and MCP explicit authentication setup. It must
// be invoked before Run, typically behind an application's --login flag.
func (s *Server) Login(ctx context.Context, options LoginOptions) error {
	// New declarations own their selected method; a legacy method override cannot
	// silently change them. LoginAuth is the richer explicit setup API.
	if options.Method == "" {
		if err := s.LoginAuth(ctx, service.LoginOptions{}); err != nil {
			return err
		}
	} else {
		s.mu.Lock()
		hasDeclarations := len(s.authRuntimes) != 0
		s.mu.Unlock()

		if hasDeclarations {
			return errors.New("declarative auth selects its method in configuration; use LoginAuth")
		}
	}

	setups, err := s.loginSetups()
	if err != nil {
		return err
	}

	defer func() {
		s.mu.Lock()
		s.loggingIn = false
		s.mu.Unlock()
	}()

	names := make([]string, 0, len(setups))
	for name := range setups {
		names = append(names, name)
	}

	sort.Strings(names)

	var failures []error

	for _, name := range names {
		if ctx.Err() != nil {
			return errors.Join(append(failures, ctx.Err())...)
		}

		if login := setups[name]; login != nil {
			if err := login(ctx, options); err != nil {
				failures = append(failures, fmt.Errorf("%s: %w", name, err))
			}
		}
	}

	return errors.Join(failures...)
}

func (s *Server) loginSetups() (map[string]func(context.Context, provider.LoginOptions) error, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started || s.loggingIn {
		return nil, errors.New("connection login must happen before Run")
	}

	s.loggingIn = true

	setups := make(map[string]func(context.Context, provider.LoginOptions) error, len(s.setups)+len(s.mcpSetups))
	for name, setup := range s.setups {
		setups["provider/"+name] = setup.login
		if setup.login == nil && setup.check != nil {
			setups["provider/"+name] = func(ctx context.Context, _ provider.LoginOptions) error { return setup.check(ctx) }
		}
	}

	for name, setup := range s.mcpSetups {
		if setup.login != nil {
			setups["mcp/"+name] = func(ctx context.Context, options provider.LoginOptions) error {
				return setup.login(ctx, mcp.LoginOptions{Method: options.Method})
			}
		} else if setup.check != nil {
			setups["mcp/"+name] = func(ctx context.Context, _ provider.LoginOptions) error { return setup.check(ctx) }
		}
	}

	return setups, nil
}

// CheckAuth checks registered provider/MCP credentials without opening a listener or
// starting a login. Run also performs this preflight automatically.
func (s *Server) CheckAuth(ctx context.Context) error {
	legacy := s.checkLegacyAuth(ctx)
	s.mu.Lock()

	runtimes := make(map[string]*authRuntime, len(s.authRuntimes))
	for id, r := range s.authRuntimes {
		runtimes[id] = r
	}

	s.mu.Unlock()

	failures := []error{legacy}

	for id, runtime := range runtimes {
		status, err := runtime.driver.Inspect(ctx)
		if err != nil || (status.State != "ready" && status.State != "renewal_required" && status.State != "not_required") {
			failures = append(failures, fmt.Errorf("auth %q requires setup or is unavailable", id))
		}
	}

	return errors.Join(failures...)
}

func (s *Server) checkLegacyAuth(ctx context.Context) error {
	s.mu.Lock()

	setups := make(map[string]providerSetup, len(s.setups))
	for name, setup := range s.setups {
		setups[name] = setup
	}

	mcpChecks := make(map[string]func(context.Context) error, len(s.mcpSetups))
	for name, setup := range s.mcpSetups {
		mcpChecks[name] = setup.check
	}

	s.mu.Unlock()

	var failures []error

	for name, setup := range setups {
		if setup.check != nil {
			if err := setup.check(ctx); err != nil {
				failures = append(failures, fmt.Errorf("provider %q is not ready: %w", name, err))
			}
		}
	}

	for name, check := range mcpChecks {
		if check != nil {
			if err := check(ctx); err != nil {
				failures = append(failures, fmt.Errorf("MCP %q is not ready: %w", name, err))
			}
		}
	}

	return errors.Join(failures...)
}

func (s *Server) providerHandler(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		http.Error(w, "browser provider access is not supported", http.StatusForbidden)
		return
	}

	name := r.PathValue("provider")

	s.mu.Lock()
	client, ok := s.clientLocked(r)
	allowed := client.local || client.providers[name]
	gateway := s.providers[name]
	s.mu.Unlock()

	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	if !allowed || gateway == nil {
		http.Error(w, "provider access denied", http.StatusForbidden)
		return
	}

	if r.URL.Path == providerwire.AccessPath(name) {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	gateway.ServeHTTP(w, r)
}
