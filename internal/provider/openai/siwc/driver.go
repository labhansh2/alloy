package siwc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"alloy/credentials"
	upstream "alloy/internal/http"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
)

const (
	DriverName    = "openai_siwc"
	Endpoint      = "https://api.openai.com/v1"
	issuer        = "https://auth.openai.com"
	authorizeURL  = issuer + "/api/accounts/authorize"
	tokenURL      = issuer + "/api/accounts/oauth/token"
	jwksURL       = issuer + "/.well-known/jwks.json"
	callbackPath  = "/auth/callback"
	initialClient = "dynamic_agent_client"
)

var requestedScopes = []string{"openid", "profile", "email", "offline_access", "resource.invoke", "chatgpt.tokens.use.direct"}

type Driver struct {
	store  credentials.Store
	client *http.Client
	keys   oidc.KeySet
}

type registration struct {
	Logouts  uint64        `json:"logouts,omitempty"`
	HostID   string        `json:"host_id"`
	ClientID string        `json:"client_id,omitempty"`
	Subject  string        `json:"subject,omitempty"`
	IDToken  string        `json:"id_token,omitempty"`
	Scope    string        `json:"scope,omitempty"`
	Token    *oauth2.Token `json:"token,omitempty"`
}

func New(endpoint string, store credentials.Store) (*Driver, error) {
	if endpoint != Endpoint || store == nil {
		return nil, errors.New("managed Sign in with ChatGPT requires the fixed OpenAI API endpoint and managed storage")
	}

	client := upstream.Client(30 * time.Second)
	client.Transport = upstream.Origins(client.Transport, issuer)
	keys := oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), client), jwksURL)

	return &Driver{store: store, client: client, keys: keys}, nil
}

func load(record credentials.Record) (registration, []byte, error) {
	data, err := record.Load()
	if errors.Is(err, os.ErrNotExist) {
		return registration{}, nil, nil
	}

	var saved registration
	if err != nil || json.Unmarshal(data, &saved) != nil || saved.HostID == "" ||
		(saved.ClientID != "" && (!issuedClient(saved.ClientID) || saved.Subject == "")) ||
		(saved.Token != nil && (saved.ClientID == "" || !validToken(saved.Token))) {
		return registration{}, nil, upstream.ErrUnavailable
	}

	return saved, data, nil
}

func save(record credentials.Record, saved registration) error {
	data, err := json.Marshal(saved)
	if err != nil {
		return upstream.ErrUnavailable
	}

	return record.Save(data)
}

func issuedClient(value string) bool {
	return value != initialClient && upstream.ValidateToken(value) == nil
}

func validToken(token *oauth2.Token) bool {
	return token != nil && !token.Expiry.IsZero() && strings.EqualFold(token.TokenType, "Bearer") &&
		upstream.ValidateToken(token.AccessToken) == nil && upstream.ValidateToken(token.RefreshToken) == nil
}

func planGranted(scope string) bool {
	grants := strings.Fields(scope)
	return slices.Contains(grants, "resource.invoke") && slices.Contains(grants, "chatgpt.tokens.use.direct")
}

func (d *Driver) Inspect(ctx context.Context) (string, error) {
	state := "setup_required"

	err := d.store.WithRecord(ctx, func(record credentials.Record) error {
		saved, _, err := load(record)
		if saved.Token != nil && planGranted(saved.Scope) {
			state = "renewal_required"
			if saved.Token.Valid() {
				state = "ready"
			}
		}

		return err
	})
	if err != nil {
		return "unavailable", err
	}

	return state, nil
}

func (d *Driver) credential(ctx context.Context, renew bool) (string, error) {
	var value string

	err := d.store.WithRecord(ctx, func(record credentials.Record) error {
		saved, _, err := load(record)
		if err != nil {
			return err
		}

		if saved.Token == nil || !planGranted(saved.Scope) {
			return upstream.ErrLoginRequired
		}

		if !saved.Token.Valid() {
			if !renew {
				return upstream.ErrLoginRequired
			}

			result, err := upstream.Refresh(ctx, d.client, tokenURL, saved.ClientID, Endpoint, saved.Token.RefreshToken,
				upstream.RefreshPolicy{RequireExpiry: true, MaxLifetime: time.Hour})
			if errors.Is(err, upstream.ErrLoginRequired) {
				saved.Token, saved.Scope = nil, ""
				if err := save(record, saved); err != nil {
					return err
				}

				return upstream.ErrLoginRequired
			}

			if err != nil {
				return err
			}

			if !validToken(result.Token) || result.Token.RefreshToken == saved.Token.RefreshToken {
				return upstream.ErrUnavailable
			}

			saved.Token = result.Token
			if result.Scope != nil {
				saved.Scope = *result.Scope
			}

			if err := save(record, saved); err != nil {
				return err
			}

			if !planGranted(saved.Scope) {
				return upstream.ErrLoginRequired
			}
		}

		value = "Bearer " + saved.Token.AccessToken

		return nil
	})

	return value, err
}

func (d *Driver) CurrentBearerCredential(ctx context.Context) (string, error) {
	return d.credential(ctx, false)
}

func (d *Driver) Authenticate(r *http.Request) error {
	if r.URL == nil || r.URL.Scheme != "https" || r.URL.Host != "api.openai.com" ||
		r.URL.User != nil || r.URL.Opaque != "" || r.URL.RawPath != "" ||
		(r.Host != "" && r.Host != r.URL.Host) ||
		!((r.Method == http.MethodGet && r.URL.Path == "/v1/models") ||
			(r.Method == http.MethodPost && r.URL.Path == "/v1/responses")) {
		return errors.New("this driver supports only the OpenAI model catalog and Responses API")
	}

	value, err := d.credential(r.Context(), true)
	if err != nil {
		return err
	}

	r.Header.Set("Authorization", value)

	return nil
}

// Logout clears local authority but retains the registered account and host.
// Server logout is local; it does not revoke the OpenAI session.
func (d *Driver) Logout(ctx context.Context) error {
	return d.store.WithRecord(ctx, func(record credentials.Record) error {
		saved, data, err := load(record)
		if err != nil || data == nil {
			return err
		}

		saved.Token, saved.IDToken, saved.Scope = nil, "", ""
		saved.Logouts++

		return save(record, saved)
	})
}

func (d *Driver) Login(ctx context.Context, replace bool, open func(context.Context, string) error) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	if !replace {
		if _, err := d.credential(ctx, true); err == nil {
			return nil
		} else if !errors.Is(err, upstream.ErrLoginRequired) {
			return err
		}
	}

	var (
		saved    registration
		previous []byte
	)

	err := d.store.WithRecord(ctx, func(record credentials.Record) error {
		var err error

		saved, previous, err = load(record)
		if err != nil || previous != nil {
			return err
		}

		id, err := uuid.NewRandom()
		if err != nil {
			return upstream.ErrUnavailable
		}

		saved.HostID = id.URN()
		if err := save(record, saved); err != nil {
			return err
		}

		_, previous, err = load(record)

		return err
	})
	if err != nil {
		return err
	}

	next, err := d.authorize(ctx, saved, open)
	if err != nil {
		return err
	}

	err = d.store.WithRecord(ctx, func(record credentials.Record) error {
		_, current, err := load(record)
		if err != nil {
			return err
		}

		if !bytes.Equal(current, previous) {
			return errors.New("credentials changed during sign-in")
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		return save(record, next)
	})
	if err != nil {
		return err
	}

	if !planGranted(next.Scope) {
		return upstream.ErrLoginRequired
	}

	return nil
}

func (d *Driver) authorize(ctx context.Context, saved registration, open func(context.Context, string) error) (registration, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return registration{}, errors.New("cannot bind Sign in with ChatGPT callback")
	}
	defer listener.Close()

	state, nonce, verifier := oauth2.GenerateVerifier(), oauth2.GenerateVerifier(), oauth2.GenerateVerifier()
	config := oauth2.Config{
		ClientID:    saved.ClientID,
		RedirectURL: "http://" + listener.Addr().String() + callbackPath,
		Endpoint:    oauth2.Endpoint{AuthURL: authorizeURL, TokenURL: tokenURL, AuthStyle: oauth2.AuthStyleInParams},
		Scopes:      requestedScopes,
	}
	options := []oauth2.AuthCodeOption{
		oauth2.S256ChallengeOption(verifier),
		oauth2.SetAuthURLParam("resource", Endpoint),
		oauth2.SetAuthURLParam("nonce", nonce),
		oauth2.SetAuthURLParam("ext_agent_host_id", saved.HostID),
	}

	if saved.ClientID == "" {
		config.ClientID = initialClient

		options = append(options, oauth2.SetAuthURLParam("agent_name_hint", "Alloy"))
	} else if saved.IDToken != "" {
		options = append(options, oauth2.SetAuthURLParam("id_token_hint", saved.IDToken))
	}

	link := config.AuthCodeURL(state, options...)

	var openErr error

	values, err := upstream.Authorize(ctx, listener, callbackPath, state, func(ctx context.Context) {
		openErr = open(ctx, link)
		if openErr != nil {
			cancel()
		}
	}, func(values url.Values) error {
		return validateCallback(values, saved.ClientID)
	})

	if openErr != nil {
		// Browser launch errors may contain the URL and its ID-token hint.
		return registration{}, upstream.ErrUnavailable
	}

	if err != nil {
		return registration{}, err
	}

	if saved.ClientID == "" {
		config.ClientID = values.Get("client_id")
	}

	token, err := upstream.Exchange(ctx, d.client, config, values.Get("code"), verifier, oauth2.SetAuthURLParam("resource", Endpoint))
	if err != nil {
		return registration{}, err
	}

	rawIDToken, _ := token.Extra("id_token").(string)

	scope, ok := token.Extra("scope").(string)
	if !ok || (planGranted(scope) && (!validToken(token) || !token.Valid() || token.Expiry.After(time.Now().Add(time.Hour)))) {
		return registration{}, upstream.ErrUnavailable
	}

	idToken, err := oidc.NewVerifier(issuer, d.keys, &oidc.Config{ClientID: config.ClientID}).Verify(ctx, rawIDToken)
	if err != nil || len(idToken.Audience) != 1 || idToken.Subject == "" || idToken.Nonce != nonce ||
		(saved.Subject != "" && idToken.Subject != saved.Subject) ||
		(idToken.AccessTokenHash != "" && idToken.VerifyAccessToken(token.AccessToken) != nil) {
		return registration{}, errors.New("could not verify ChatGPT identity")
	}

	saved.ClientID, saved.Subject = config.ClientID, idToken.Subject

	saved.IDToken, saved.Scope, saved.Token = rawIDToken, scope, token
	if !planGranted(scope) {
		saved.Token = nil
	}

	return saved, nil
}

func validateCallback(values url.Values, clientID string) error {
	if len(values["iss"]) > 1 || (values.Has("iss") && values.Get("iss") != issuer) {
		return errors.New("unexpected issuer in Sign in with ChatGPT callback")
	}

	if len(values["client_id"]) > 1 ||
		(clientID == "" && !issuedClient(values.Get("client_id"))) ||
		(clientID != "" && values.Has("client_id") && values.Get("client_id") != clientID) {
		return errors.New("unexpected client in Sign in with ChatGPT callback")
	}

	return nil
}
