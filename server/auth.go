package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"

	"alloy/credentials"
	upstream "alloy/internal/http"
	mcpauth "alloy/internal/mcp/auth"
	"alloy/internal/nodesession"
	serviceidentity "alloy/internal/service"
	"alloy/mcp"
	"alloy/service"
)

type Option func(*Server)

// WithName gives managed inline/profile credentials a stable server namespace.
// Embedded applications must select it explicitly; it is not a remote identity.
func WithName(name string) Option { return func(s *Server) { s.authNamespace = name } }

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

func cloneAuth(auth service.Auth) (service.Auth, error) {
	switch a := auth.(type) {
	case service.APIKey:
		if a.Source == (service.Source{}) {
			a.Source = service.Managed()
		}

		if err := validateSource(a.Source); err != nil {
			return nil, err
		}

		if a.Header != "" {
			if _, err := upstream.APIKey(a.Header, "validation"); err != nil {
				return nil, err
			}
		}

		if a.SetupURL != "" {
			if _, err := upstream.URL(a.SetupURL); err != nil {
				return nil, errors.New("invalid setup URL")
			}
		}

		return a, nil
	case service.OAuth:
		if a.Source == (service.Source{}) {
			a.Source = service.Managed()
		}

		if a.Source.Type != "managed" || a.Source.Env != "" {
			return nil, errors.New("OAuth requires a managed credential source")
		}

		a.Scopes = slices.Clone(a.Scopes)
		a.Policy = upstream.CloneOAuthPolicy(a.Policy)

		return a, nil
	case service.NoAuth:
		return a, nil
	case mcp.NativeAuthorization:
		return a, nil
	case service.Reference:
		if err := nodesession.ValidateName(a.Profile); err != nil {
			return nil, errors.New("invalid auth reference")
		}

		if len(a.Apply) > 1 {
			return nil, errors.New("select at most one authentication application")
		}

		a.Apply = slices.Clone(a.Apply)

		return a, nil
	case service.Custom:
		if err := nodesession.ValidateName(a.Driver); err != nil {
			return nil, errors.New("invalid auth driver reference")
		}

		return a, nil
	case mcp.Authorization:
		a.Scopes = slices.Clone(a.Scopes)
		a.IdentityFields = slices.Clone(a.IdentityFields)

		return a, nil
	default:
		return nil, errors.New("explicit supported authentication is required; use service.NoAuth for public upstreams")
	}
}

var environmentName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func validateSource(source service.Source) error {
	switch source.Type {
	case "managed":
		if source.Env == "" {
			return nil
		}
	case "environment":
		if environmentName.MatchString(source.Env) {
			return nil
		}
	}

	return errors.New("invalid credential source")
}

// compileAuthLocked prepares but does not commit a runtime until the connection
// itself validates. It never calls any driver method or reads credentials.
func (s *Server) compileAuthLocked(id, endpoint string, auth service.Auth, policy service.Policy) (*authRuntime, string, error) {
	if policy.Account != "" {
		if err := nodesession.ValidateName(policy.Account); err != nil || policy.Account == "." || policy.Account == ".." {
			return nil, "", errors.New("invalid authentication account slot")
		}
	}

	originalID := id

	if ref, ok := auth.(service.Reference); ok {
		if len(ref.Apply) > 1 {
			return nil, "", errors.New("select at most one authentication application")
		}

		declaration := s.authProfiles[ref.Profile]
		if declaration == nil {
			return nil, "", errors.New("unknown auth profile")
		}

		id = ref.Profile
		auth = declaration

		if len(ref.Apply) == 1 {
			header := ref.Apply[0].Header

			key, ok := auth.(service.APIKey)
			if header == "" || !ok || (key.Header != "" && !strings.EqualFold(key.Header, header)) {
				return nil, "", errors.New("incompatible auth application")
			}

			key.Header = header
			auth = key
		}
	}

	declaration, err := cloneAuth(auth)
	if err != nil {
		return nil, "", err
	}

	method := declaration.AuthMethod()
	if len(policy.Methods) > 0 && !slices.Contains(policy.Methods, method) {
		return nil, "", errors.New("authentication method is not supported by this adapter")
	}

	// Validate the consuming protocol on every binding, including a reference
	// to a profile whose runtime has already been constructed by another kind.
	switch method {
	case "mcp_oauth", "mcp_native":
		if !strings.HasPrefix(originalID, "mcp/") {
			return nil, "", errors.New("MCP authorization may only authenticate an MCP resource")
		}
	case "oauth":
		if strings.HasPrefix(originalID, "mcp/") {
			return nil, "", errors.New("MCP requires mcp.Authorization, not generic OAuth")
		}
	}

	u, err := upstream.URL(endpoint)
	if err != nil || !upstream.SafePath(u.Path) {
		return nil, "", errors.New("invalid service endpoint")
	}

	if key, ok := declaration.(service.APIKey); ok {
		if key.Header != "" && policy.APIKeyHeader != "" && !strings.EqualFold(key.Header, policy.APIKeyHeader) {
			return nil, "", errors.New("API-key application is not supported by this adapter")
		}

		if key.Header == "" {
			key.Header = policy.APIKeyHeader
		}

		key.Header = http.CanonicalHeaderKey(key.Header)
		if key.Header == "" {
			return nil, "", errors.New("generic API-key authentication requires an explicit header")
		}

		switch key.Header {
		case "Host", "Content-Length", "Content-Type", "Connection", "Upgrade", "Transfer-Encoding", "Trailer", "Te", "Proxy-Authorization", "Cookie", "Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto":
			return nil, "", errors.New("API key cannot use a transport, cookie, or forwarding header")
		}

		if key.SetupURL == "" {
			key.SetupURL = policy.SetupURL
		}

		declaration, err = cloneAuth(key)
		if err != nil {
			return nil, "", err
		}
	}
	// Named sharing is intentionally conservative: API keys may share only the
	// same origin/application. Resource-bound OAuth/MCP/custom drivers also bind
	// the exact endpoint. No credential sharing is inferred across audiences.
	target := upstream.Origin(u)
	if method != "api_key" && method != "none" {
		target = endpoint
	}

	boundDeclaration := declaration
	if key, ok := declaration.(service.APIKey); ok {
		// Setup guidance is not authority: fixing a documentation URL must not
		// invalidate the credential or prevent otherwise compatible sharing.
		key.SetupURL = ""
		boundDeclaration = key
	}
	// New marker-only declarations would otherwise encode like NoAuth ({}).
	// Preserve existing non-marker binding encodings for Go SDK consumers.
	bindingMethod := ""
	if method == "mcp_native" {
		bindingMethod = method
	}

	encoded, err := json.Marshal(struct {
		ID          string
		Namespace   string
		Target      string
		Account     string
		Method      string `json:",omitempty"`
		Declaration service.Auth
	}{id, s.authNamespace, target, policy.Account, bindingMethod, boundDeclaration})
	if err != nil {
		return nil, "", errors.New("cannot encode authentication binding")
	}

	digest := sha256.Sum256(encoded)

	binding := hex.EncodeToString(digest[:])
	if runtime := s.authRuntimes[id]; runtime != nil {
		if runtime.binding != binding {
			return nil, "", errors.New("shared auth profile has incompatible endpoint, method, source, or application")
		}

		return runtime, id, nil
	}

	var (
		store    credentials.Store
		rawStore credentials.Store
	)

	needsStore := false

	switch a := declaration.(type) {
	case service.APIKey:
		needsStore = a.Source.Type == "managed"
	case service.OAuth, mcp.Authorization, mcp.NativeAuthorization:
		needsStore = true
	case service.Custom:
		_, injected := s.authStores[id]
		needsStore = injected || s.authNamespace != ""
	}

	if needsStore {
		var injected bool

		store, injected = s.authStores[id]
		if injected && store == nil {
			return nil, "", errors.New("injected credential store must not be nil")
		}

		if store == nil {
			if s.authNamespace == "" {
				return nil, "", errors.New("managed credentials require server.WithName or an injected credential store")
			}

			account := policy.Account
			if account == "" {
				account = "default"
			}
			// A refresh for one profile must not hold every unrelated profile's
			// storage lock. Accounts within a profile retain store semantics.
			store, err = credentials.NewStore(credentials.Namespace{Server: s.authNamespace, Integration: serviceidentity.StorageIntegration(id), Account: account})
			if err != nil {
				return nil, "", err
			}
		}

		rawStore = store
		store = upstream.BoundStore(store, binding)
	}

	var (
		driver            service.Driver
		currentCredential func(context.Context) (string, error)
	)

	switch a := declaration.(type) {
	case service.APIKey:
		manager, err := upstream.NewKeyProfile(store, a.Header, a.Source.Env)
		if err != nil {
			return nil, "", err
		}

		setup := service.Setup{Method: method, URL: a.SetupURL, Environment: a.Source.Env}
		currentCredential = manager.CurrentCredential
		driver = builtinDriver{inspect: manager.Inspect, authenticate: manager.Authenticate, setup: setup,
			login: func(ctx context.Context, options service.LoginOptions) error {
				read := options.ReadSecret
				if read == nil {
					read = func(ctx context.Context) (string, error) {
						if err := ctx.Err(); err != nil {
							return "", err
						}

						if a.SetupURL != "" {
							fmt.Fprintf(os.Stderr, "Create an API key at %s\n", a.SetupURL)
						}

						return upstream.ReadSecret("API key (hidden): ")
					}
				}

				return manager.Login(ctx, options.Replace, func(ctx context.Context) (string, error) {
					value, err := read(ctx)
					if err != nil {
						return "", err
					}

					if err := upstream.ValidateToken(value); err != nil {
						return "", err
					}

					if err := s.validateKey(ctx, id, a.Header, value); err != nil {
						return "", err
					}

					return value, nil
				})
			}}
	case service.OAuth:
		manager, err := upstream.NewOAuthProfile(upstream.OAuthProfileConfig{Issuer: a.Issuer, AuthorizationURL: a.AuthorizationURL, TokenURL: a.TokenURL,
			ClientID: a.ClientID, RedirectURL: a.RedirectURL, Resource: a.Resource, Scopes: a.Scopes, Policy: a.Policy}, store)
		if err != nil {
			return nil, "", err
		}

		currentCredential = manager.CurrentCredential

		setupMethod := method
		if a.Policy != nil && a.Policy.Method != "" {
			setupMethod = a.Policy.Method
		}

		base := builtinDriver{inspect: manager.Inspect, authenticate: manager.Authenticate, setup: service.Setup{Method: setupMethod},
			login: func(ctx context.Context, options service.LoginOptions) error {
				open := options.OpenBrowser
				if open == nil {
					open = upstream.OpenBrowser
				}

				if err := manager.Login(ctx, options.Replace, open); err != nil {
					if errors.Is(err, upstream.ErrLoginRequired) {
						return service.ErrSetupRequired
					}

					return err
				}

				return nil
			}}
		driver = base

		if manager.RetainsRegistration() {
			driver = logoutDriver{Driver: base, logout: manager.Logout}
		}
	case service.NoAuth:
		currentCredential = func(context.Context) (string, error) { return "", nil }
		driver = builtinDriver{inspect: func(context.Context) (string, error) { return "not_required", nil }, authenticate: func(*http.Request) error { return nil }, login: func(context.Context, service.LoginOptions) error { return nil }, setup: service.Setup{Method: method}}
	case service.Custom:
		factory := s.authDrivers[a.Driver]
		if factory == nil {
			return nil, "", errors.New("unknown trusted authentication driver")
		}
		// Factory construction must be side-effect-free. Execution is explicit.
		driver, err = factory(service.DriverConfig{Endpoint: endpoint, Store: store})
		if err != nil || driver == nil {
			return nil, "", errors.New("could not construct authentication driver")
		}
	case mcp.Authorization:
		manager, err := mcpauth.New(mcpauth.Config{URL: endpoint, Store: store, Issuer: a.Issuer, ResourceMetadataURL: a.ResourceMetadataURL, ClientID: a.ClientID, RedirectURL: a.RedirectURL, Scopes: a.Scopes, IntrospectionURL: a.IntrospectionURL, IdentityFields: a.IdentityFields})
		if err != nil {
			return nil, "", err
		}

		driver = builtinDriver{inspect: manager.Inspect, authenticate: manager.Authenticate, setup: service.Setup{Method: method}, login: func(ctx context.Context, options service.LoginOptions) error {
			if options.Replace {
				return errors.New("MCP authorization does not support replacement; use explicit logout/setup")
			}

			return manager.LoginWithBrowser(ctx, options.OpenBrowser)
		}}
	case mcp.NativeAuthorization:
		manager, err := mcpauth.NewNative(mcpauth.Config{URL: endpoint, Store: store})
		if err != nil {
			return nil, "", err
		}

		driver = nativeMCPDriver{manager}
	}

	header := ""
	if key, ok := declaration.(service.APIKey); ok {
		header = key.Header
	} else if method == "oauth" {
		header = "Authorization"
	} else if bearer, ok := driver.(interface {
		CurrentBearerCredential(context.Context) (string, error)
	}); ok {
		header, currentCredential = "Authorization", bearer.CurrentBearerCredential
	}

	return &authRuntime{driver: driver, binding: binding, store: rawStore, header: header, currentCredential: currentCredential}, id, nil
}

func (s *Server) commitAuthLocked(id, resource string, runtime *authRuntime) {
	if s.authRuntimes == nil {
		s.authRuntimes = make(map[string]*authRuntime)
		s.resourceAuth = make(map[string]string)
	}

	s.authRuntimes[id] = runtime
	s.resourceAuth[resource] = id
}

type builtinDriver struct {
	inspect      func(context.Context) (string, error)
	login        func(context.Context, service.LoginOptions) error
	authenticate func(*http.Request) error
	setup        service.Setup
}

// logoutDriver adds registration-retaining local logout to an OAuth declaration.
type logoutDriver struct {
	service.Driver
	logout func(context.Context) error
}

func (d logoutDriver) Logout(ctx context.Context) error { return d.logout(ctx) }

type nativeMCPDriver struct{ manager *mcpauth.Native }

func (d nativeMCPDriver) Inspect(ctx context.Context) (service.Status, error) {
	state, err := d.manager.Inspect(ctx)
	return service.Status{State: state, Setup: service.Setup{Method: "mcp_native"}}, err
}

func (d nativeMCPDriver) Login(ctx context.Context, options service.LoginOptions) error {
	if options.Replace {
		return errors.New("native MCP setup does not support replacement; use explicit logout/setup")
	}

	return d.manager.Login(ctx, options.OpenBrowser)
}

func (d nativeMCPDriver) Authenticate(r *http.Request) error { return d.manager.Authenticate(r) }

func (d nativeMCPDriver) ObserveResponse(r *http.Response) error { return d.manager.ObserveResponse(r) }

func (d builtinDriver) Inspect(ctx context.Context) (service.Status, error) {
	state, err := d.inspect(ctx)
	return service.Status{State: state, Setup: d.setup}, err
}
func (d builtinDriver) Login(ctx context.Context, o service.LoginOptions) error {
	return d.login(ctx, o)
}
func (d builtinDriver) Authenticate(r *http.Request) error { return d.authenticate(r) }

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
	if driver, ok := runtime.driver.(interface{ Logout(context.Context) error }); ok {
		remove = driver.Logout
	}

	if err := remove(ctx); err != nil {
		return nil, errors.New("could not remove managed credential record")
	}

	slices.Sort(affected)

	return affected, nil
}
