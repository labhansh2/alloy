package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"alloy/credentials"
	upstream "alloy/internal/http"

	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

func (m *Manager) Login(ctx context.Context, method string) error {
	if _, present, err := m.environmentAuth(); present {
		if err == nil {
			m.output("MCP: using the configured bearer token override (remote access not verified).")
		}

		return err
	}

	if method != "" && method != "browser" {
		return errors.New("MCP OAuth supports the browser login method")
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	return m.config.Store.WithRecord(ctx, func(record credentials.Record) error {
		saved, err := m.load(record)
		if err != nil {
			return err
		}

		if saved.Token != nil && !saved.Token.Valid() {
			dead, err := m.refresh(ctx, saved)
			if err != nil && !dead {
				return err
			}

			if dead {
				saved.Token = nil
			}

			if err := save(record, saved); err != nil {
				return err
			}
		}

		if saved.Token != nil && m.config.IntrospectionURL != "" {
			active, err := m.active(ctx, saved)
			if err != nil {
				return err
			}

			if !active {
				saved.Token = nil
				if err := save(record, saved); err != nil {
					return err
				}
			}
		}

		if saved.Token != nil {
			m.output("MCP OAuth: reusing saved credentials.")
			return nil
		}

		return m.browserLogin(ctx, record, saved)
	})
}

// LoginWithBrowser keeps interaction owned by the embedding caller. A per-call
// copy prevents races with request-time authentication and keeps consent URLs
// out of daemon logs when they are delivered over protected management IPC.
func (m *Manager) LoginWithBrowser(ctx context.Context, open func(context.Context, string) error) error {
	if open == nil {
		return m.Login(ctx, "browser")
	}

	copy := *m

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var browserError error

	copy.browser = func(ctx context.Context, link string) error {
		browserError = open(ctx, link)
		if browserError != nil {
			cancel()
		}

		return browserError
	}
	copy.output = func(string) {}

	err := copy.Login(ctx, "browser")

	if browserError != nil {
		return browserError
	}

	return err
}

func (m *Manager) discover(ctx context.Context) (*oauthex.AuthServerMeta, error) {
	metadataURL := m.config.ResourceMetadataURL
	if metadataURL == "" {
		resource, _ := url.Parse(m.endpoint)
		metadataURL = m.resourceOrigin + "/.well-known/oauth-protected-resource" + strings.TrimSuffix(resource.EscapedPath(), "/")
	}

	resource, err := oauthex.GetProtectedResourceMetadata(ctx, metadataURL, m.endpoint, m.client)
	if err != nil || resource == nil {
		return nil, errors.New("cannot verify MCP protected-resource metadata")
	}

	issuer := m.config.Issuer
	if issuer == "" {
		if len(resource.AuthorizationServers) != 1 || !sameOrigin(resource.AuthorizationServers[0], m.resourceOrigin) {
			return nil, &SetupRequirement{code: "issuer_approval_required"}
		}

		issuer = resource.AuthorizationServers[0]
	}

	if !slices.Contains(resource.AuthorizationServers, issuer) {
		return nil, errors.New("MCP resource does not advertise the configured issuer")
	}

	u, _ := url.Parse(issuer)
	issuerOrigin := origin(u)

	metadata, err := oauthex.GetAuthServerMeta(ctx, issuerOrigin+"/.well-known/oauth-authorization-server"+strings.TrimSuffix(u.EscapedPath(), "/"), issuer, m.client)
	if err == nil && metadata == nil {
		metadata, err = oauthex.GetAuthServerMeta(ctx, issuerOrigin+"/.well-known/openid-configuration"+strings.TrimSuffix(u.EscapedPath(), "/"), issuer, m.client)
	}

	if err == nil && metadata == nil {
		metadata, err = oauthex.GetAuthServerMeta(ctx, strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration", issuer, m.client)
	}

	if err != nil || metadata == nil || metadata.Issuer != issuer ||
		!slices.Contains(metadata.CodeChallengeMethodsSupported, "S256") ||
		!sameOrigin(metadata.AuthorizationEndpoint, issuerOrigin) || !sameOrigin(metadata.TokenEndpoint, issuerOrigin) {
		return nil, errors.New("cannot verify MCP OAuth metadata and S256 PKCE support")
	}

	return metadata, nil
}

func (m *Manager) browserLogin(ctx context.Context, record credentials.Record, saved *savedConnection) error {
	metadata, err := m.discover(ctx)
	if err != nil {
		return err
	}

	if saved.Issuer != "" && (saved.Issuer != metadata.Issuer ||
		saved.Config.Endpoint.AuthURL != metadata.AuthorizationEndpoint || saved.Config.Endpoint.TokenURL != metadata.TokenEndpoint) {
		return errors.New("MCP OAuth issuer or endpoints changed; use a separate credential record")
	}

	redirect := saved.Config.RedirectURL
	if redirect == "" {
		redirect = m.config.RedirectURL
	}

	address := "127.0.0.1:0"

	if redirect != "" {
		u, _ := url.Parse(redirect)
		address = u.Host
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", address)
	if err != nil {
		return errors.New("cannot bind MCP OAuth callback; free the configured or saved loopback port and retry")
	}
	defer listener.Close()

	if saved.Config.ClientID == "" {
		clientID := m.config.ClientID
		if clientID == "" {
			redirect = "http://" + listener.Addr().String() + "/oauth/callback"

			clientID, err = m.register(ctx, metadata, redirect)
			if err != nil {
				return err
			}
		}

		saved.Resource, saved.Issuer = m.endpoint, metadata.Issuer
		saved.RegisteredClient = m.config.ClientID
		saved.Config = oauth2.Config{
			ClientID: clientID, RedirectURL: redirect, Scopes: m.config.Scopes,
			Endpoint: oauth2.Endpoint{AuthURL: metadata.AuthorizationEndpoint, TokenURL: metadata.TokenEndpoint, AuthStyle: oauth2.AuthStyleInParams},
		}
		// Retain the registration even if the user cancels consent.
		if err := save(record, saved); err != nil {
			return err
		}
	}

	state, verifier := rand.Text(), oauth2.GenerateVerifier()
	resource := oauth2.SetAuthURLParam("resource", m.endpoint)
	link := saved.Config.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), resource)

	code, err := m.authorize(ctx, listener, state, link, saved.Issuer, metadata.AuthorizationResponseIssParameterSupported)
	if err != nil {
		return err
	}

	token, err := upstream.Exchange(ctx, m.client, saved.Config, code, verifier, resource)
	if err != nil || !validFreshToken(token) {
		return errors.New("MCP OAuth exchange failed or omitted a usable bearer token")
	}

	identity := make(map[string]string)

	for _, field := range m.config.IdentityFields {
		value, _ := token.Extra(field).(string)
		if saved.Identity[field] != "" && saved.Identity[field] != value {
			return errors.New("MCP OAuth account identity changed; use a separate credential record")
		}

		if value != "" {
			identity[field] = value
		}
	}

	saved.Token, saved.Identity = token, identity
	if err := save(record, saved); err != nil {
		return err
	}

	m.output("MCP OAuth: browser authorization saved securely.")

	return nil
}

// OAuth2 treats a zero expiry as unspecified. Do not turn an explicit zero
// lifetime (or an overflowing lifetime) into a non-expiring credential.
func validFreshToken(token *oauth2.Token) bool {
	if !validToken(token) {
		return false
	}

	if raw := token.Extra("expires_in"); raw != nil {
		var value string

		switch raw := raw.(type) {
		case float64:
			value = strconv.FormatFloat(raw, 'f', -1, 64)
		case int64:
			value = strconv.FormatInt(raw, 10)
		case string:
			value = raw
		default:
			return false
		}

		seconds, err := strconv.ParseInt(value, 10, 64)
		if err != nil || seconds <= 0 || seconds > 366*24*60*60 {
			return false
		}
	}

	return token.Valid()
}

func (m *Manager) register(ctx context.Context, metadata *oauthex.AuthServerMeta, redirect string) (string, error) {
	issuer, _ := url.Parse(metadata.Issuer)
	if !sameOrigin(metadata.RegistrationEndpoint, origin(issuer)) {
		return "", &SetupRequirement{code: "client_registration_required"}
	}

	if !slices.Contains(metadata.TokenEndpointAuthMethodsSupported, "none") {
		return "", &SetupRequirement{code: "client_registration_required"}
	}

	registration, err := oauthex.RegisterClient(ctx, metadata.RegistrationEndpoint, &oauthex.ClientRegistrationMetadata{
		ClientName: "Alloy", RedirectURIs: []string{redirect}, GrantTypes: []string{"authorization_code", "refresh_token"},
		ResponseTypes: []string{"code"}, TokenEndpointAuthMethod: "none", Scope: strings.Join(m.config.Scopes, " "),
		ApplicationType: "native",
	}, m.client)
	if err != nil || registration == nil || registration.ClientID == "" || registration.ClientSecret != "" ||
		registration.TokenEndpointAuthMethod != "none" || !slices.Contains(registration.RedirectURIs, redirect) {
		return "", errors.New("MCP OAuth public-client registration failed")
	}

	return registration.ClientID, nil
}
