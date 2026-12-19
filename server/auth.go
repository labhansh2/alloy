package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"time"

	"alloy/credentials"
	upstream "alloy/internal/http"
	mcpauth "alloy/internal/mcp/auth"
	"alloy/internal/nodesession"
	serviceidentity "alloy/internal/service"
	"alloy/service"
)

type Option func(*Server)

// WithCredentialStore injects a Go-only backend. ID is the named profile, or
// "http/<name>", "provider/<name>", or "mcp/<name>" for inline authentication.
func WithCredentialStore(id string, store credentials.Store) Option {
	return func(s *Server) {
		if s.authStores == nil {
			s.authStores = make(map[string]credentials.Store)
		}

		s.authStores[id] = store
	}
}

func WithAuthDriver(name string, factory service.DriverFactory) Option {
	return func(s *Server) {
		if s.authDrivers == nil {
			s.authDrivers = make(map[string]service.DriverFactory)
		}

		s.authDrivers[name] = factory
	}
}

type authRuntime struct {
	driver            service.Driver
	observeMCP        func(*http.Response) error
	binding           string
	store             credentials.Store
	header            string
	currentCredential func(context.Context) (string, error)
}

// AddAuth declares optional named sharing. Inline authentication is the default.
// No credentials, browser, driver, or upstream are accessed during registration.
func (s *Server) AddAuth(name string, declaration service.Auth) error {
	if err := nodesession.ValidateName(name); err != nil || name == "." || name == ".." {
		return errors.New("invalid auth profile name")
	}

	copy, err := cloneAuth(declaration)
	if err != nil {
		return err
	}

	if _, ok := copy.(service.Reference); ok {
		return errors.New("auth profiles cannot reference other profiles")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started || s.loggingIn {
		return errors.New("auth profiles must be declared before Run")
	}

	if s.authProfiles[name] != nil {
		return errors.New("auth profile already declared")
	}

	if s.authProfiles == nil {
		s.authProfiles = make(map[string]service.Auth)
	}

	s.authProfiles[name] = copy

	return nil
}

// compileAuthLocked prepares but does not commit a runtime until the connection
// itself validates. It never calls any driver method or reads credentials.
func (s *Server) compileAuthLocked(resource, endpoint string, auth service.Auth, policy service.Policy) (*authRuntime, string, error) {
	profile, err := s.resolveAuthLocked(resource, endpoint, auth, policy)
	if err != nil {
		return nil, "", err
	}

	id := profile.id

	if runtime := s.authRuntimes[id]; runtime != nil {
		if runtime.binding != profile.binding {
			return nil, "", errors.New("shared auth profile has incompatible endpoint, method, source, or application")
		}

		return runtime, id, nil
	}

	rawStore, err := s.authStoreLocked(id, policy.Account, profile.declaration)
	if err != nil {
		return nil, "", err
	}

	var store credentials.Store
	if rawStore != nil {
		store = upstream.BoundStore(rawStore, profile.binding)
	}

	runtime, err := s.newAuthRuntimeLocked(id, endpoint, profile.declaration, store)
	if err != nil {
		return nil, "", err
	}

	runtime.binding = profile.binding
	runtime.store = rawStore

	return runtime, id, nil
}

// Only the coordinator retains the unwrapped store for explicit deletion.
func (s *Server) authStoreLocked(id, account string, declaration service.Auth) (credentials.Store, error) {
	store, injected := s.authStores[id]

	switch a := declaration.(type) {
	case service.APIKey:
		if a.Source.Type != "managed" {
			return nil, nil
		}
	case service.Custom:
		if !injected && s.namespace == "" {
			return nil, nil
		}
	case service.NoAuth:
		return nil, nil
	}

	if err := s.bindStorage(context.Background()); err != nil {
		return nil, err
	}

	if injected {
		if store == nil {
			return nil, errors.New("injected credential store must not be nil")
		}

		return store, nil
	}

	if s.namespace == "" {
		return nil, errors.New("managed credentials require server.WithName or an injected credential store")
	}

	if account == "" {
		account = "default"
	}

	// Give each profile its own storage lock so unrelated refreshes can proceed.
	return credentials.NewStore(credentials.Namespace{
		Server: s.namespace, Integration: serviceidentity.StorageIntegration(id), Account: account,
	})
}

func (s *Server) commitAuthLocked(id, resource string, runtime *authRuntime) {
	if s.authRuntimes == nil {
		s.authRuntimes = make(map[string]*authRuntime)
		s.resourceAuth = make(map[string]string)
	}

	s.authRuntimes[id] = runtime
	s.resourceAuth[resource] = id
}

// AuthStatus inspects one resource ("http/name", "provider/name", "mcp/name")
// without refreshing, discovery, or setup. Driver failures are sanitized.
func (s *Server) AuthStatus(ctx context.Context, resource string) (service.Status, error) {
	s.mu.Lock()

	runtime := s.authRuntimes[s.resourceAuth[resource]]
	if runtime == nil {
		runtime = s.authRuntimes[resource]
	}

	s.mu.Unlock()

	if runtime == nil {
		return service.Status{}, errors.New("unknown declarative resource")
	}

	status, err := runtime.driver.Inspect(ctx)
	if ctx.Err() != nil {
		return service.Status{State: "unavailable"}, ctx.Err()
	}

	if err != nil {
		return service.Status{State: "unavailable"}, service.ErrUnavailable
	}

	s.mu.Lock()
	c := s.httpConnections[resource]
	s.mu.Unlock()

	if c != nil {
		status.Verification = c.cached(ctx)
	}

	return status, nil
}

func (s *Server) warnAuth(ctx context.Context) {
	// Startup diagnostics are advisory. Share one budget across all profiles
	// so contention on a credential lock cannot hold up local readiness.
	ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()

	s.mu.Lock()

	runtimes := make(map[string]*authRuntime, len(s.authRuntimes))
	for id, runtime := range s.authRuntimes {
		runtimes[id] = runtime
	}

	s.mu.Unlock()

	for id, runtime := range runtimes {
		if ctx.Err() != nil {
			return
		}

		status, err := runtime.driver.Inspect(ctx)
		if ctx.Err() != nil {
			return
		}

		if err != nil || (status.State != "ready" && status.State != "renewal_required" && status.State != "not_required") {
			log.Printf("Alloy auth %q is unavailable; inspect authentication status and run explicit setup if required", id)
		}
	}
}

// LoginAuth explicitly sets up selected profiles/resources; no selection means
// all bound declarative profiles. Shared profiles run only once, in stable order.
// It may run alongside Run so setup need not restart unrelated capabilities.
func (s *Server) LoginAuth(ctx context.Context, options service.LoginOptions, selections ...string) error {
	s.mu.Lock()

	if s.loggingIn {
		s.mu.Unlock()
		return errors.New("connection login is in progress")
	}

	selected := make(map[string]*authRuntime)

	if len(selections) == 0 {
		for id, r := range s.authRuntimes {
			selected[id] = r
		}
	}

	for _, selection := range selections {
		id := selection
		if resource, ok := s.resourceAuth[selection]; ok {
			id = resource
		}

		if s.authRuntimes[id] == nil {
			s.mu.Unlock()
			return errors.New("unknown or unbound authentication selection")
		}

		selected[id] = s.authRuntimes[id]
	}

	s.loggingIn = true
	s.mu.Unlock()

	defer func() { s.mu.Lock(); s.loggingIn = false; s.mu.Unlock() }()

	ids := make([]string, 0, len(selected))
	for id := range selected {
		ids = append(ids, id)
	}

	slices.Sort(ids)

	var failures []error

	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}

		err := selected[id].driver.Login(ctx, options)
		if err == nil {
			s.mu.Lock()

			var resources []string

			for resource, connection := range s.httpConnections {
				if s.resourceAuth[resource] == id && connection.config.Verify != nil {
					resources = append(resources, resource)
				}
			}

			s.mu.Unlock()
			slices.Sort(resources)

			for _, resource := range resources {
				if _, verifyErr := s.VerifyAuth(ctx, resource); verifyErr != nil {
					err = errors.Join(err, verifyErr)
				}
			}
		}

		if err != nil {
			if ctx.Err() != nil {
				return errors.Join(append(failures, ctx.Err())...)
			}

			cause := service.ErrUnavailable

			var requirement *mcpauth.SetupRequirement

			if errors.Is(err, service.ErrSetupRequired) {
				cause = service.ErrSetupRequired
			}

			if errors.Is(err, service.ErrVerificationFailed) {
				cause = service.ErrVerificationFailed
			}

			if errors.As(err, &requirement) {
				cause = requirement
			}

			failures = append(failures, fmt.Errorf("auth %q setup failed: %w", id, cause))
		}
	}

	return errors.Join(failures...)
}

// LogoutAuth clears one managed profile's local authority and reports all affected
// resources. A driver may retain registration metadata. This is not upstream
// revocation and cannot recall in-flight authority.
func (s *Server) LogoutAuth(ctx context.Context, selection string) ([]string, error) {
	s.mu.Lock()

	id := selection
	if resource, ok := s.resourceAuth[selection]; ok {
		id = resource
	}

	runtime := s.authRuntimes[id]
	if runtime == nil || runtime.store == nil {
		s.mu.Unlock()
		return nil, errors.New("selection has no managed credential record")
	}

	if s.loggingIn {
		s.mu.Unlock()
		return nil, errors.New("connection setup is in progress")
	}

	s.loggingIn = true

	var affected []string

	for resource, profile := range s.resourceAuth {
		if profile == id {
			affected = append(affected, resource)
		}
	}

	s.mu.Unlock()

	defer func() { s.mu.Lock(); s.loggingIn = false; s.mu.Unlock() }()

	remove := func(ctx context.Context) error { return credentials.Delete(ctx, runtime.store) }
	if driver, ok := runtime.driver.(service.LogoutDriver); ok {
		remove = driver.Logout
	}

	if err := remove(ctx); err != nil {
		return nil, errors.New("could not remove managed credential record")
	}

	slices.Sort(affected)

	return affected, nil
}
