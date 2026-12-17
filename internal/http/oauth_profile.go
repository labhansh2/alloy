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

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
)

// OAuthProfileConfig is a supported public-client OAuth declaration, not MCP
// discovery policy. Secrets and tokens live exclusively in the injected store.
type OAuthProfileConfig struct {
	Issuer, AuthorizationURL, TokenURL string
	ClientID, RedirectURL, Resource    string
	Scopes                             []string
	Policy                             *OAuthPolicy
}

type OAuthProfile struct {
	config OAuthProfileConfig
	store  credentials.Store
	keys   oidc.KeySet
}

type oauthProfileRecord struct {
	AuthorizationURL string        `json:"authorization_url,omitempty"`
	TokenURL         string        `json:"token_url,omitempty"`
	Logouts          uint64        `json:"logouts,omitempty"`
	HostID           string        `json:"host_id,omitempty"`
	ClientID         string        `json:"client_id,omitempty"`
	Subject          string        `json:"subject,omitempty"`
	IDToken          string        `json:"id_token,omitempty"`
	Scope            string        `json:"scope,omitempty"`
	Token            *oauth2.Token `json:"token,omitempty"`
}

func validOAuthRedirect(value string) bool {
	redirect, err := url.Parse(value)

	port := 0
	if err == nil {
		port, _ = strconv.Atoi(redirect.Port())
	}

	return err == nil && redirect.Scheme == "http" && redirect.User == nil && redirect.RawQuery == "" && redirect.Fragment == "" &&
		port > 0 && port <= 65535 && !redirect.ForceQuery && redirect.RawPath == "" && redirect.Path != "" && SafePath(redirect.Path) &&
		net.ParseIP(redirect.Hostname()) != nil && net.ParseIP(redirect.Hostname()).IsLoopback()
}

func NewOAuthProfile(config OAuthProfileConfig, store credentials.Store) (*OAuthProfile, error) {
	config.Policy = CloneOAuthPolicy(config.Policy)
	dynamic := config.Policy != nil && config.Policy.Dynamic != nil

	if !dynamic && !validOAuthRedirect(config.RedirectURL) {
		return nil, errors.New("OAuth requires a registered fixed literal-loopback redirect URL")
	}

	if store == nil || (!dynamic && config.ClientID == "") {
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

	if err := validateOAuthPolicy(config); err != nil {
		return nil, err
	}

	config.Scopes = slices.Clone(config.Scopes)

	profile := &OAuthProfile{config: config, store: store}
	if identity := profile.identity(); identity != nil {
		issuer, _ := URL(config.Issuer)
		client := Client(30 * time.Second)
		client.Transport = Origins(client.Transport, Origin(issuer))
		profile.keys = oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), client), identity.JWKSURL)
	}

	return profile, nil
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
	if json.Unmarshal(data, &saved) != nil || !p.validEndpoints(saved.AuthorizationURL, saved.TokenURL) || !p.validRecord(saved) {
		return oauthProfileRecord{}, nil, ErrUnavailable
	}

	return saved, data, nil
}

func (p *OAuthProfile) validRecord(saved oauthProfileRecord) bool {
	dynamic := p.dynamic()
	identity := p.identity()

	if dynamic == nil {
		if saved.ClientID != "" {
			return false
		}
	} else {
		if saved.ClientID != "" && !p.issuedClient(saved.ClientID) {
			return false
		}

		if saved.Token != nil && saved.ClientID == "" {
			return false
		}
	}

	if identity != nil {
		if saved.HostID == "" || ValidateToken(saved.HostID) != nil {
			return false
		}

		if dynamic != nil && (saved.ClientID != "") != (saved.Subject != "") {
			return false
		}

		if saved.IDToken != "" && ValidateToken(saved.IDToken) != nil {
			return false
		}
	} else if saved.HostID != "" || saved.Subject != "" || saved.IDToken != "" {
		return false
	}

	if saved.Token != nil && !p.validToken(saved.Token) {
		return false
	}

	return true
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

		if saved.Token != nil && p.hasRequiredScopes(saved.Scope) {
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
	return p.credential(ctx, true)
}

func (p *OAuthProfile) credential(ctx context.Context, renew bool) (string, error) {
	var value string

	err := p.store.WithRecord(ctx, func(r credentials.Record) error {
		saved, _, err := p.load(r)
		if err != nil {
			return err
		}

		if saved.Token == nil || !p.hasRequiredScopes(saved.Scope) {
			return ErrLoginRequired
		}

		if !saved.Token.Valid() {
			if !renew {
				return ErrLoginRequired
			}

			clientID := p.config.ClientID
			if p.dynamic() != nil {
				clientID = saved.ClientID
			}

			policy := p.tokenPolicy()

			renewal, err := Refresh(ctx, p.client(saved.AuthorizationURL, saved.TokenURL), saved.TokenURL, clientID, p.config.Resource, saved.Token.RefreshToken,
				RefreshPolicy{RequireExpiry: true, MaxLifetime: p.maxLifetime(), RequireRotation: policy.RequireRotation})
			if errors.Is(err, ErrLoginRequired) {
				saved.Token, saved.Scope = nil, ""
				if err := saveOAuthProfile(r, saved); err != nil {
					return err
				}

				return ErrLoginRequired
			}

			if err != nil {
				return err
			}

			if !p.validToken(renewal.Token) || (policy.RequireRotation && renewal.Token.RefreshToken == saved.Token.RefreshToken) {
				return ErrUnavailable
			}

			if len(p.requiredScopes()) == 0 && renewal.Scope != nil && !includesScopes(*renewal.Scope, p.config.Scopes) {
				return ErrUnavailable
			}

			saved.Token = renewal.Token
			if renewal.Scope != nil {
				saved.Scope = *renewal.Scope
			}

			if !p.hasRequiredScopes(saved.Scope) {
				saved.Token = nil
				if err := saveOAuthProfile(r, saved); err != nil {
					return err
				}

				return ErrLoginRequired
			}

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
	if !p.requestAllowed(r) {
		return errors.New("request is not permitted by this OAuth policy")
	}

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
	value, err := p.credential(ctx, false)
	if err != nil {
		return "", err
	}

	return "Bearer " + value, nil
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

func (p *OAuthProfile) Logout(ctx context.Context) error {
	return p.store.WithRecord(ctx, func(r credentials.Record) error {
		saved, data, err := p.load(r)
		if err != nil || data == nil {
			return err
		}

		saved.Token, saved.IDToken, saved.Scope = nil, "", ""
		saved.Logouts++

		return saveOAuthProfile(r, saved)
	})
}

func (p *OAuthProfile) Login(ctx context.Context, replace bool, open func(context.Context, string) error) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	if !replace {
		if _, err := p.credential(ctx, true); err == nil {
			return nil
		} else if !errors.Is(err, ErrLoginRequired) {
			return err
		}
	}

	auth, token, err := p.discover(ctx)
	if err != nil {
		return err
	}

	var (
		saved    oauthProfileRecord
		previous []byte
	)

	if err := p.store.WithRecord(ctx, func(r credentials.Record) error {
		current, data, err := p.load(r)
		if err != nil {
			return err
		}

		saved = current

		if identity := p.identity(); identity != nil && saved.HostID == "" {
			id, err := uuid.NewRandom()
			if err != nil {
				return ErrUnavailable
			}

			saved.HostID = id.URN()
			saved.AuthorizationURL, saved.TokenURL = auth, token
			if err := saveOAuthProfile(r, saved); err != nil {
				return err
			}

			saved, data, err = p.load(r)
			if err != nil {
				return err
			}
		}

		previous = data

		return nil
	}); err != nil {
		return err
	}

	var (
		redirect     *url.URL
		callbackPath string
	)

	if dynamic := p.dynamic(); dynamic != nil {
		listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
		if err != nil {
			return errors.New("cannot bind registered OAuth callback")
		}
		defer listener.Close()

		callbackPath = dynamic.CallbackPath
		redirect = &url.URL{Scheme: "http", Host: listener.Addr().String(), Path: callbackPath}

		return p.authorize(ctx, saved, previous, auth, token, redirect, callbackPath, listener, open)
	}

	redirect, _ = url.Parse(p.config.RedirectURL)
	callbackPath = redirect.Path

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", redirect.Host)
	if err != nil {
		return errors.New("cannot bind registered OAuth callback")
	}
	defer listener.Close()

	return p.authorize(ctx, saved, previous, auth, token, redirect, callbackPath, listener, open)
}

func (p *OAuthProfile) authorize(ctx context.Context, saved oauthProfileRecord, previous []byte, auth, token string, redirect *url.URL, callbackPath string, listener net.Listener, open func(context.Context, string) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	stateBytes := make([]byte, 32)
	if _, err := rand.Read(stateBytes); err != nil {
		return ErrUnavailable
	}

	state := base64.RawURLEncoding.EncodeToString(stateBytes)
	verifier := oauth2.GenerateVerifier()
	nonce := ""

	clientID := p.config.ClientID
	if dynamic := p.dynamic(); dynamic != nil {
		clientID = saved.ClientID
		if clientID == "" {
			clientID = dynamic.InitialClientID
		}
	}

	config := oauth2.Config{ClientID: clientID, RedirectURL: redirect.String(), Scopes: p.config.Scopes,
		Endpoint: oauth2.Endpoint{AuthURL: auth, TokenURL: token, AuthStyle: oauth2.AuthStyleInParams}}

	options := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}
	if p.config.Resource != "" {
		options = append(options, oauth2.SetAuthURLParam("resource", p.config.Resource))
	}

	if identity := p.identity(); identity != nil {
		nonce = oauth2.GenerateVerifier()
		options = append(options, oauth2.SetAuthURLParam(identity.HostIDParam, saved.HostID), oauth2.SetAuthURLParam("nonce", nonce))
	}

	if dynamic := p.dynamic(); dynamic != nil {
		if saved.ClientID == "" {
			if dynamic.AgentHintParam != "" {
				options = append(options, oauth2.SetAuthURLParam(dynamic.AgentHintParam, dynamic.AgentHint))
			}
		} else if saved.IDToken != "" {
			options = append(options, oauth2.SetAuthURLParam("id_token_hint", saved.IDToken))
		}
	}

	link := config.AuthCodeURL(state, options...)

	var openErr error

	values, err := Authorize(ctx, listener, callbackPath, state, func(ctx context.Context) {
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

		if p.dynamic() != nil {
			if len(q["client_id"]) > 1 {
				return errors.New("OAuth callback has duplicate client")
			}

			if saved.ClientID == "" {
				if !p.issuedClient(q.Get("client_id")) {
					return errors.New("OAuth callback has invalid client")
				}
			} else if q.Has("client_id") && q.Get("client_id") != saved.ClientID {
				return errors.New("OAuth callback client mismatch")
			}
		}

		return nil
	})

	if openErr != nil {
		// Browser launch errors may include authorization URLs with identity hints.
		if p.identity() != nil {
			return ErrUnavailable
		}

		return openErr
	}

	if err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if p.dynamic() != nil && saved.ClientID == "" {
		config.ClientID = values.Get("client_id")
	}

	exchangeOptions := []oauth2.AuthCodeOption{}
	if p.config.Resource != "" {
		exchangeOptions = append(exchangeOptions, oauth2.SetAuthURLParam("resource", p.config.Resource))
	}

	authority, err := Exchange(ctx, p.client(auth, token), config, values.Get("code"), verifier, exchangeOptions...)
	if err != nil {
		return err
	}

	policy := p.tokenPolicy()

	scope, scopeOK := authority.Extra("scope").(string)
	if policy.RequireScopeResponse && !scopeOK {
		return ErrUnavailable
	}

	bearer := p.hasRequiredScopes(scope)
	if len(p.requiredScopes()) == 0 && scopeOK && !includesScopes(scope, p.config.Scopes) {
		return ErrUnavailable
	}

	if bearer && (!p.validToken(authority) || !authority.Expiry.After(time.Now()) || authority.Expiry.After(time.Now().Add(p.maxLifetime()))) {
		return ErrUnavailable
	}

	next := saved
	next.AuthorizationURL, next.TokenURL = auth, token

	if p.dynamic() != nil && saved.ClientID == "" {
		next.ClientID = config.ClientID
	}

	if identity := p.identity(); identity != nil {
		rawIDToken, _ := authority.Extra("id_token").(string)
		verifier := oidc.NewVerifier(p.config.Issuer, p.keys, &oidc.Config{ClientID: config.ClientID})

		idToken, err := verifier.Verify(ctx, rawIDToken)
		if err != nil || len(idToken.Audience) != 1 || idToken.Subject == "" || idToken.Nonce != nonce ||
			(saved.Subject != "" && idToken.Subject != saved.Subject) ||
			(idToken.AccessTokenHash != "" && idToken.VerifyAccessToken(authority.AccessToken) != nil) {
			return errors.New("could not verify OAuth identity")
		}

		next.Subject, next.IDToken = idToken.Subject, rawIDToken
	}

	next.Scope = scope
	if bearer {
		next.Token = authority
	} else {
		next.Token = nil
	}

	if err := p.store.WithRecord(ctx, func(r credentials.Record) error {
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

		return saveOAuthProfile(r, next)
	}); err != nil {
		return err
	}

	if len(p.requiredScopes()) > 0 && !p.hasRequiredScopes(next.Scope) {
		return ErrLoginRequired
	}

	return nil
}
