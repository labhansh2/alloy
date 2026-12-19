package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"

	"alloy/credentials"
	upstream "alloy/internal/http"
	mcpauth "alloy/internal/mcp/auth"
	"alloy/mcp"
	"alloy/service"
)

// newAuthRuntimeLocked maps a validated declaration to its driver once per
// binding. Construction must not read credentials or execute lifecycle methods.
func (s *Server) newAuthRuntimeLocked(id, endpoint, binding string, declaration service.Auth, rawStore credentials.Store) (*authRuntime, error) {
	var store credentials.Store
	if rawStore != nil {
		store = upstream.BoundStore(rawStore, binding)
	}

	switch a := declaration.(type) {
	case service.APIKey:
		return s.newKeyRuntime(id, a, store)
	case service.OAuth:
		return newOAuthRuntime(a, store)
	case service.NoAuth:
		return &authRuntime{
			currentCredential: func(context.Context) (string, error) { return "", nil },
			driver: builtinDriver{
				inspect:      func(context.Context) (string, error) { return "not_required", nil },
				authenticate: func(*http.Request) error { return nil },
				login:        func(context.Context, service.LoginOptions) error { return nil },
				setup:        service.Setup{Method: a.AuthMethod()},
			},
		}, nil
	case service.Custom:
		return newCustomRuntime(s.authDrivers[a.Driver], endpoint, store)
	case mcp.Authorization:
		return newMCPRuntime(endpoint, a, store)
	case mcp.NativeAuthorization:
		manager, err := mcpauth.NewNative(mcpauth.Config{URL: endpoint, Store: store})
		if err != nil {
			return nil, err
		}

		driver := logoutDriver{
			Driver: nativeMCPDriver{manager},
			logout: func(ctx context.Context) error {
				return manager.GuardLogout(func() error { return credentials.Delete(ctx, rawStore) })
			},
		}

		return &authRuntime{driver: driver, observeMCP: manager.ObserveResponse}, nil
	default:
		return nil, errors.New("unsupported authentication method")
	}
}

func (s *Server) newKeyRuntime(id string, a service.APIKey, store credentials.Store) (*authRuntime, error) {
	manager, err := upstream.NewKeyProfile(store, a.Header, a.Source.Env)
	if err != nil {
		return nil, err
	}

	setup := service.Setup{Method: a.AuthMethod(), URL: a.SetupURL, Environment: a.Source.Env}

	driver := builtinDriver{
		inspect:      manager.Inspect,
		authenticate: manager.Authenticate,
		setup:        setup,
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
		},
	}

	return &authRuntime{driver: driver, header: a.Header, currentCredential: manager.CurrentCredential}, nil
}

func newOAuthRuntime(a service.OAuth, store credentials.Store) (*authRuntime, error) {
	manager, err := upstream.NewOAuthProfile(upstream.OAuthProfileConfig{
		Issuer:           a.Issuer,
		AuthorizationURL: a.AuthorizationURL,
		TokenURL:         a.TokenURL,
		ClientID:         a.ClientID,
		RedirectURL:      a.RedirectURL,
		Resource:         a.Resource,
		Scopes:           a.Scopes,
		Policy:           a.Policy,
	}, store)
	if err != nil {
		return nil, err
	}

	setupMethod := a.AuthMethod()
	if a.Policy != nil && a.Policy.Method != "" {
		setupMethod = a.Policy.Method
	}

	base := builtinDriver{
		inspect:      manager.Inspect,
		authenticate: manager.Authenticate,
		setup:        service.Setup{Method: setupMethod},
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
		},
	}

	var driver service.Driver = base

	if manager.RetainsRegistration() {
		driver = logoutDriver{Driver: base, logout: manager.Logout}
	}

	return &authRuntime{driver: driver, header: "Authorization", currentCredential: manager.CurrentCredential}, nil
}

func newCustomRuntime(factory service.DriverFactory, endpoint string, store credentials.Store) (*authRuntime, error) {
	if factory == nil {
		return nil, errors.New("unknown trusted authentication driver")
	}

	// Factory construction must be side-effect-free. Execution is explicit.
	driver, err := factory(service.DriverConfig{Endpoint: endpoint, Store: store})
	if err != nil || driver == nil {
		return nil, errors.New("could not construct authentication driver")
	}

	runtime := &authRuntime{driver: driver}
	if observer, ok := driver.(service.ResponseObserver); ok {
		runtime.observeMCP = func(r *http.Response) error {
			return observer.ObserveResponse(r.Request.Context(), r.StatusCode, slices.Clone(r.Header.Values("WWW-Authenticate")))
		}
	}

	if bearer, ok := driver.(service.BearerCredentialSource); ok {
		runtime.header, runtime.currentCredential = "Authorization", bearer.CurrentBearerCredential
	}

	return runtime, nil
}

func newMCPRuntime(endpoint string, a mcp.Authorization, store credentials.Store) (*authRuntime, error) {
	manager, err := mcpauth.New(mcpauth.Config{
		URL:                 endpoint,
		Store:               store,
		Issuer:              a.Issuer,
		ResourceMetadataURL: a.ResourceMetadataURL,
		ClientID:            a.ClientID,
		RedirectURL:         a.RedirectURL,
		Scopes:              a.Scopes,
		IntrospectionURL:    a.IntrospectionURL,
		IdentityFields:      a.IdentityFields,
	})
	if err != nil {
		return nil, err
	}

	driver := builtinDriver{
		inspect:      manager.Inspect,
		authenticate: manager.Authenticate,
		setup:        service.Setup{Method: a.AuthMethod()},
		login: func(ctx context.Context, options service.LoginOptions) error {
			if options.Replace {
				return errors.New("MCP authorization does not support replacement; use explicit logout/setup")
			}

			return manager.LoginWithBrowser(ctx, options.OpenBrowser)
		},
	}

	return &authRuntime{driver: driver}, nil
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

func (d builtinDriver) Inspect(ctx context.Context) (service.Status, error) {
	state, err := d.inspect(ctx)
	return service.Status{State: state, Setup: d.setup}, err
}

func (d builtinDriver) Login(ctx context.Context, o service.LoginOptions) error {
	return d.login(ctx, o)
}

func (d builtinDriver) Authenticate(r *http.Request) error { return d.authenticate(r) }
