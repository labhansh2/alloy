package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"alloy/credentials"
	"alloy/internal/credentialstore"
	"alloy/internal/localstate"
	"alloy/mcp"
	"alloy/provider"
	"alloy/provider/openai"
	"alloy/server"

	"charm.land/huh/v2"
	"golang.org/x/term"
)

var resourceNames = []string{"openai", "notion", "gemini", "anthropic"}

func knownResource(name string) bool { return slices.Contains(resourceNames, name) }

func resourceStore(cfg config, name string) (credentials.Store, error) {
	return credentials.NewStore(credentials.Namespace{Server: cfg.Account, Integration: name, Account: "default"})
}

func notionConfig(cfg config) (mcp.Config, error) {
	store, err := resourceStore(cfg, "notion")
	if err != nil {
		return mcp.Config{}, err
	}

	return mcp.OAuth(mcp.OAuthConfig{URL: "https://mcp.notion.com/mcp", Store: store, Scopes: []string{"default"}, IntrospectionURL: "https://mcp.notion.com/introspect", IdentityFields: []string{"user_id", "workspace_id"}})
}

func keyProvider(cfg config, name string) (provider.Config, error) {
	store, err := resourceStore(cfg, name)
	if err != nil {
		return provider.Config{}, err
	}

	base, header := "https://api.anthropic.com", "X-Api-Key"
	if name == "gemini" {
		base, header = "https://generativelanguage.googleapis.com", "X-Goog-Api-Key"
	}

	load := func(ctx context.Context) (string, error) {
		var key string

		err := store.WithRecord(ctx, func(record credentials.Record) error { data, err := record.Load(); key = string(data); return err })

		return key, err
	}

	return provider.Config{BaseURL: base, CheckAuth: func(ctx context.Context) error { _, err := load(ctx); return err }, Auth: func(r *http.Request) error {
		key, err := load(r.Context())
		if err != nil {
			return err
		}

		if name == "gemini" {
			q := r.URL.Query()
			q.Del("key")
			q.Del("access_token")
			r.URL.RawQuery = q.Encode()
			r.Header.Del("X-Goog-User-Project")
		}

		auth, err := provider.APIKey(header, key)
		if err != nil {
			return err
		}

		return auth(r)
	}}, nil
}

func compose(cfg config) (*server.Server, error) {
	srv := server.New()

	for _, name := range cfg.Resources {
		if !knownResource(name) {
			return nil, fmt.Errorf("unknown configured resource %q", name)
		}

		if name == "notion" {
			connection, err := notionConfig(cfg)
			if err != nil {
				return nil, err
			}
			// A logged-out/expired upstream must not stop the personal daemon.
			connection.CheckAuth = nil
			if slices.Contains(cfg.SignedOut, name) {
				connection.Auth = func(*http.Request) error { return errors.New("resource is signed out") }
			}

			if err := srv.AddMCP(name, connection); err != nil {
				return nil, err
			}

			continue
		}

		connection := openai.Provider(openai.WithAccount(cfg.Account), openai.WithoutEnvironmentCredentials())

		if name != "openai" {
			var err error

			connection, err = keyProvider(cfg, name)
			if err != nil {
				return nil, err
			}
		}

		connection.CheckAuth = nil
		if slices.Contains(cfg.SignedOut, name) {
			connection.Auth = func(*http.Request) error { return errors.New("resource is signed out") }
		}

		if err := srv.AddProvider(name, connection); err != nil {
			return nil, err
		}
	}

	for name, profile := range cfg.HarnessProfiles {
		if err := srv.AddHarnessProfile(name, profile); err != nil {
			return nil, err
		}
	}

	return srv, nil
}

type serviceView struct {
	Name       string `json:"name"`
	Configured bool   `json:"configured"`
	Auth       string `json:"auth"`
}

func (a *app) services(ctx context.Context, cfg config) error {
	views := make([]serviceView, 0, len(resourceNames))
	for _, name := range resourceNames {
		v := serviceView{Name: name, Configured: slices.Contains(cfg.Resources, name), Auth: "not configured"}
		if v.Configured {
			checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := checkResource(checkCtx, cfg, name)

			cancel()

			v.Auth = "credentials available (not a remote entitlement check)"
			if err != nil {
				v.Auth = "authentication needs attention"
			}

			if slices.Contains(cfg.SignedOut, name) {
				v.Auth = "signed out"
			}
		}

		views = append(views, v)
	}

	return a.output(views, func() {
		for _, v := range views {
			fmt.Fprintf(a.out, "%s  %s\n", v.Name, v.Auth)
		}
	})
}

func checkResource(ctx context.Context, cfg config, name string) error {
	if slices.Contains(cfg.SignedOut, name) {
		return errors.New("resource is signed out")
	}

	if name == "notion" {
		c, err := notionConfig(cfg)
		if err != nil {
			return err
		}

		return c.CheckAuth(ctx)
	}

	c := openai.Provider(openai.WithAccount(cfg.Account), openai.WithoutEnvironmentCredentials())

	if name != "openai" {
		var err error

		c, err = keyProvider(cfg, name)
		if err != nil {
			return err
		}
	}

	return c.CheckAuth(ctx)
}

func (a *app) login(ctx context.Context, cfg config, args []string) error {
	if len(args) > 0 && args[0] == "all" {
		return a.loginAll(ctx, cfg, args[1:])
	}

	names := []string{}
	method := ""

	if len(args) > 0 {
		names = append(names, args[0])
	}

	if len(args) == 3 {
		method = args[2]
	}

	if len(names) == 0 {
		if !a.interactive() {
			return errors.New("select a resource explicitly for noninteractive login")
		}

		options := make([]huh.Option[string], 0, len(resourceNames))
		for _, name := range resourceNames {
			options = append(options, huh.NewOption(name, name))
		}

		if err := huh.NewForm(huh.NewGroup(huh.NewMultiSelect[string]().Title("Log in to server resources").Options(options...).Value(&names))).WithInput(a.in).WithOutput(a.out).RunWithContext(ctx); err != nil {
			return err
		}
	}

	for _, name := range names {
		if err := a.loginResource(ctx, cfg, name, method); err != nil {
			return fmt.Errorf("%s login: %w", name, err)
		}

		if !slices.Contains(cfg.Resources, name) {
			cfg.Resources = append(cfg.Resources, name)
		}

		cfg.SignedOut = slices.DeleteFunc(cfg.SignedOut, func(s string) bool { return s == name })
		if err := a.saveResources(ctx, cfg); err != nil {
			return err
		}
	}

	return a.services(ctx, cfg)
}

func (a *app) loginResource(ctx context.Context, cfg config, name, method string) error {
	if name == "openai" {
		if method == "token" && a.tokenFile(name) != "" {
			secret, err := credentialstore.ReadPrivateFile(a.tokenFile(name))
			if err != nil {
				return err
			}

			return openai.LoginAPIKey(ctx, strings.TrimSpace(string(secret)), openai.WithAccount(cfg.Account))
		}

		if !a.interactive() {
			return errors.New("OpenAI login currently requires an interactive terminal; credentials are never accepted in arguments")
		}

		return openai.Provider(openai.WithAccount(cfg.Account), openai.WithoutEnvironmentCredentials()).Login(ctx, provider.LoginOptions{Method: method})
	}

	if name == "notion" {
		if !a.interactive() {
			return errors.New("Notion OAuth requires an interactive browser login")
		}

		c, err := notionConfig(cfg)
		if err != nil {
			return err
		}

		return c.Login(ctx, mcp.LoginOptions{Method: method})
	}

	if method == "browser" {
		return errors.New("this resource supports API keys only; use --method token")
	}

	var (
		secret []byte
		err    error
	)

	if path := a.tokenFile(name); path != "" {
		secret, err = credentialstore.ReadPrivateFile(path)
	} else {
		if !a.interactive() {
			return errors.New("API key login needs a terminal or ALLOY_LOGIN_TOKEN_FILE pointing to a 0600 file")
		}

		fmt.Fprintf(a.out, "%s API key (hidden): ", name)
		secret, err = term.ReadPassword(int(a.in.Fd()))
		fmt.Fprintln(a.out)
	}

	if err != nil {
		return err
	}

	key := strings.TrimSpace(string(secret))
	if _, err := provider.APIKey("X-Api-Key", key); err != nil {
		return err
	}

	store, err := resourceStore(cfg, name)
	if err != nil {
		return err
	}

	return store.WithRecord(ctx, func(record credentials.Record) error { return record.Save([]byte(key)) })
}

func (a *app) saveResources(ctx context.Context, cfg config) error {
	live := a.view(ctx, cfg.Name).Live
	if live {
		if err := stop(ctx, a.root, cfg.Name); err != nil {
			return err
		}
	}

	if err := localstateWriteConfig(a.root, cfg); err != nil {
		return err
	}

	if live {
		return start(ctx, a.root, cfg.Name)
	}

	return nil
}

func localstateWriteConfig(root string, cfg config) error {
	dir, err := localstate.Directory(root, cfg.Name)
	if err != nil {
		return err
	}

	return localstate.WriteJSON(filepath.Join(dir, "server.json"), cfg)
}

func (a *app) logout(ctx context.Context, cfg config, name string) error {
	// Stop the daemon first: cached upstream authority must not survive logout.
	live := a.view(ctx, cfg.Name).Live
	if err := stop(ctx, a.root, cfg.Name); err != nil {
		return err
	}

	var err error
	if name == "openai" {
		err = openai.Logout(ctx, openai.WithAccount(cfg.Account))
	} else {
		store, storeErr := resourceStore(cfg, name)
		if storeErr != nil {
			return storeErr
		}

		err = credentials.Delete(ctx, store)
	}

	if err != nil {
		return err
	}

	if !slices.Contains(cfg.SignedOut, name) {
		cfg.SignedOut = append(cfg.SignedOut, name)
	}

	if err := localstateWriteConfig(a.root, cfg); err != nil {
		return err
	}

	if live {
		if err := start(ctx, a.root, cfg.Name); err != nil {
			return err
		}
	}

	return a.services(ctx, cfg)
}
