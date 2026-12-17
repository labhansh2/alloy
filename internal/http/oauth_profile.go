package http

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"alloy/credentials"
	"golang.org/x/oauth2"
)

// OAuthProfileConfig is a supported public-client OAuth declaration, not MCP
// discovery policy. Secrets and tokens live exclusively in the injected store.
type OAuthProfileConfig struct {
	Issuer, AuthorizationURL, TokenURL string
	ClientID, RedirectURL, Resource    string
	Scopes                             []string
}

type OAuthProfile struct {
	config OAuthProfileConfig
	store  credentials.Store
}

type oauthProfileRecord struct {
	AuthorizationURL string        `json:"authorization_url"`
	TokenURL         string        `json:"token_url"`
	Token            *oauth2.Token `json:"token,omitempty"`
}

func NewOAuthProfile(config OAuthProfileConfig, store credentials.Store) (*OAuthProfile, error) {
	redirect, err := url.Parse(config.RedirectURL)

	port := 0
	if err == nil {
		port, _ = strconv.Atoi(redirect.Port())
	}

	if err != nil || redirect.Scheme != "http" || redirect.User != nil || redirect.RawQuery != "" || redirect.Fragment != "" ||
		port < 1 || port > 65535 || redirect.ForceQuery || redirect.RawPath != "" || redirect.Path == "" || !SafePath(redirect.Path) || net.ParseIP(redirect.Hostname()) == nil || !net.ParseIP(redirect.Hostname()).IsLoopback() {
		return nil, errors.New("OAuth requires a registered fixed literal-loopback redirect URL")
	}

	if store == nil || config.ClientID == "" {
		return nil, errors.New("OAuth requires managed storage and a registered public client ID")
	}

	if (config.AuthorizationURL == "") != (config.TokenURL == "") {
		return nil, errors.New("OAuth requires both authorization and token endpoints")
	}

	if config.Issuer == "" && config.TokenURL == "" {
		return nil, errors.New("OAuth requires an approved issuer or explicit endpoints")
	}

	for _, value := range []string{config.Issuer, config.AuthorizationURL, config.TokenURL, config.Resource} {
		if value != "" {
			if _, err := URL(value); err != nil {
				return nil, errors.New("invalid OAuth endpoint or resource")
			}
		}
	}

	if config.Issuer != "" && config.TokenURL != "" {
		issuer, _ := URL(config.Issuer)
		for _, value := range []string{config.AuthorizationURL, config.TokenURL} {
			u, _ := URL(value)
			if Origin(u) != Origin(issuer) {
				return nil, errors.New("OAuth endpoints must use the approved issuer origin")
			}
		}
	}

	for _, scope := range config.Scopes {
		if scope == "" || strings.ContainsAny(scope, " \t\r\n") {
			return nil, errors.New("invalid OAuth scope")
		}
	}

	config.Scopes = slices.Clone(config.Scopes)

	return &OAuthProfile{config: config, store: store}, nil
}

func (p *OAuthProfile) load(r credentials.Record) (oauthProfileRecord, []byte, error) {
	data, err := r.Load()
	if errors.Is(err, os.ErrNotExist) {
		return oauthProfileRecord{}, nil, nil
	}

	if err != nil {
		return oauthProfileRecord{}, nil, ErrUnavailable
	}

	var saved oauthProfileRecord
	if json.Unmarshal(data, &saved) != nil || !p.validEndpoints(saved.AuthorizationURL, saved.TokenURL) ||
		(saved.Token != nil && (ValidateToken(saved.Token.AccessToken) != nil || !strings.EqualFold(saved.Token.TokenType, "Bearer"))) {
		return oauthProfileRecord{}, nil, ErrUnavailable
	}

	return saved, data, nil
}

func (p *OAuthProfile) validEndpoints(auth, token string) bool {
	a, errA := URL(auth)

	t, errT := URL(token)
	if errA != nil || errT != nil {
		return false
	}

	if p.config.TokenURL != "" {
		return auth == p.config.AuthorizationURL && token == p.config.TokenURL
	}

	i, _ := URL(p.config.Issuer)

	return Origin(a) == Origin(i) && Origin(t) == Origin(i)
}

func (p *OAuthProfile) Inspect(ctx context.Context) (string, error) {
	state := "setup_required"

	err := p.store.WithRecord(ctx, func(r credentials.Record) error {
		saved, _, err := p.load(r)
		if err != nil {
			return err
		}

		if saved.Token != nil {
			if saved.Token.Valid() {
				state = "ready"
			} else if saved.Token.RefreshToken != "" {
				state = "renewal_required"
			}
		}

		return nil
	})
	if err != nil {
		return "unavailable", err
	}

	return state, nil
}

func (p *OAuthProfile) client(auth, token string) *http.Client {
	a, _ := URL(auth)
	t, _ := URL(token)

	return &http.Client{Transport: Origins(nativeTransport, Origin(a), Origin(t)), Timeout: 30 * time.Second, CheckRedirect: RejectRedirect}
}

func (p *OAuthProfile) token(ctx context.Context) (string, error) {
	var value string

	err := p.store.WithRecord(ctx, func(r credentials.Record) error {
		saved, _, err := p.load(r)
		if err != nil {
			return err
		}

		if saved.Token == nil {
			return ErrLoginRequired
		}

		if !saved.Token.Valid() {
			renewed, err := Refresh(ctx, p.client(saved.AuthorizationURL, saved.TokenURL), saved.TokenURL, p.config.ClientID, p.config.Resource, saved.Token.RefreshToken, RefreshPolicy{RequireExpiry: true})
			if err != nil {
				if errors.Is(err, ErrLoginRequired) {
					saved.Token = nil
					if err := saveOAuthProfile(r, saved); err != nil {
						return err
					}
				}

				return err
			}

			if renewed.Scope != nil && !includesScopes(*renewed.Scope, p.config.Scopes) {
				return ErrUnavailable
			}

			saved.Token = renewed.Token
			if err := saveOAuthProfile(r, saved); err != nil {
				return err
			}
		}

		value = saved.Token.AccessToken

		return nil
	})

	return value, err
}

func saveOAuthProfile(r credentials.Record, saved oauthProfileRecord) error {
	data, err := json.Marshal(saved)
	if err != nil {
		return ErrUnavailable
	}

	return r.Save(data)
}

func includesScopes(granted string, requested []string) bool {
	fields := strings.Fields(granted)
	for _, scope := range requested {
		if !slices.Contains(fields, scope) {
			return false
		}
	}

	return true
}

func (p *OAuthProfile) Authenticate(r *http.Request) error {
	value, err := p.token(r.Context())
	if err != nil {
		return err
	}

	r.Header.Set("Authorization", "Bearer "+value)

	return nil
}

func (p *OAuthProfile) Check(ctx context.Context) error { _, err := p.token(ctx); return err }

// CurrentCredential is inspection only: an expired token is not renewed.
func (p *OAuthProfile) CurrentCredential(ctx context.Context) (string, error) {
	var value string

	err := p.store.WithRecord(ctx, func(r credentials.Record) error {
		saved, _, err := p.load(r)
		if err != nil {
			return err
		}

		if saved.Token == nil || !saved.Token.Valid() {
			return ErrLoginRequired
		}

		value = "Bearer " + saved.Token.AccessToken

		return nil
	})

	return value, err
}

func (p *OAuthProfile) discover(ctx context.Context) (string, string, error) {
	if p.config.TokenURL != "" {
		return p.config.AuthorizationURL, p.config.TokenURL, nil
	}

	issuer, _ := URL(p.config.Issuer)
	metadata := *issuer
	metadata.Path = "/.well-known/oauth-authorization-server" + strings.TrimSuffix(issuer.Path, "/")
	client := &http.Client{Transport: Origins(nativeTransport, Origin(issuer)), Timeout: 30 * time.Second, CheckRedirect: RejectRedirect}
	r, _ := http.NewRequestWithContext(ctx, http.MethodGet, metadata.String(), nil)

	response, err := client.Do(r)
	if err != nil {
		return "", "", ErrUnavailable
	}
	defer response.Body.Close()

	data, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))

	var document struct {
		Issuer           string   `json:"issuer"`
		AuthorizationURL string   `json:"authorization_endpoint"`
		TokenURL         string   `json:"token_endpoint"`
		PKCE             []string `json:"code_challenge_methods_supported"`
		ResponseTypes    []string `json:"response_types_supported"`
	}
	if err != nil || len(data) > 1<<20 || response.StatusCode != http.StatusOK || json.Unmarshal(data, &document) != nil ||
		document.Issuer != p.config.Issuer || !slices.Contains(document.PKCE, "S256") || !slices.Contains(document.ResponseTypes, "code") || !p.validEndpoints(document.AuthorizationURL, document.TokenURL) {
		return "", "", ErrUnavailable
	}

	return document.AuthorizationURL, document.TokenURL, nil
}

func (p *OAuthProfile) Login(ctx context.Context, replace bool, open func(context.Context, string) error) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	if !replace {
		if _, err := p.token(ctx); err == nil {
			return nil
		} else if !errors.Is(err, ErrLoginRequired) {
			return err
		}
	}

	var previous []byte

	if err := p.store.WithRecord(ctx, func(r credentials.Record) error {
		_, data, err := p.load(r)
		previous = data
		return err
	}); err != nil {
		return err
	}

	auth, token, err := p.discover(ctx)
	if err != nil {
		return err
	}

	redirect, _ := url.Parse(p.config.RedirectURL)

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", redirect.Host)
	if err != nil {
		return errors.New("cannot bind registered OAuth callback")
	}
	defer listener.Close()

	stateBytes := make([]byte, 32)
	if _, err := rand.Read(stateBytes); err != nil {
		return ErrUnavailable
	}

	state := base64.RawURLEncoding.EncodeToString(stateBytes)
	verifier := oauth2.GenerateVerifier()
	config := oauth2.Config{ClientID: p.config.ClientID, RedirectURL: p.config.RedirectURL, Scopes: p.config.Scopes,
		Endpoint: oauth2.Endpoint{AuthURL: auth, TokenURL: token, AuthStyle: oauth2.AuthStyleInParams}}

	options := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}
	if p.config.Resource != "" {
		options = append(options, oauth2.SetAuthURLParam("resource", p.config.Resource))
	}

	link := config.AuthCodeURL(state, options...)

	var openErr error

	values, err := Authorize(ctx, listener, redirect.Path, state, func(ctx context.Context) {
		openErr = open(ctx, link)
		if openErr != nil {
			cancel()
		}
	}, func(q url.Values) error {
		if len(q["iss"]) > 1 {
			return errors.New("OAuth callback has duplicate issuer")
		}

		if issuer := q.Get("iss"); issuer != "" && issuer != p.config.Issuer {
			return errors.New("OAuth callback issuer mismatch")
		}

		return nil
	})

	if openErr != nil {
		return openErr
	}

	if err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	exchangeOptions := []oauth2.AuthCodeOption{}
	if p.config.Resource != "" {
		exchangeOptions = append(exchangeOptions, oauth2.SetAuthURLParam("resource", p.config.Resource))
	}

	authority, err := Exchange(ctx, p.client(auth, token), config, values.Get("code"), verifier, exchangeOptions...)
	if err != nil {
		return err
	}

	if ValidateToken(authority.AccessToken) != nil || !strings.EqualFold(authority.TokenType, "Bearer") || !authority.Expiry.After(time.Now()) || authority.Expiry.After(time.Now().Add(366*24*time.Hour)) {
		return ErrUnavailable
	}

	if scope, ok := authority.Extra("scope").(string); ok && !includesScopes(scope, p.config.Scopes) {
		return ErrUnavailable
	}

	return p.store.WithRecord(ctx, func(r credentials.Record) error {
		_, current, err := p.load(r)
		if err != nil {
			return err
		}

		if !bytes.Equal(current, previous) {
			return errors.New("credentials changed during login; refusing to replace newer authority")
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		return saveOAuthProfile(r, oauthProfileRecord{AuthorizationURL: auth, TokenURL: token, Token: authority})
	})
}
