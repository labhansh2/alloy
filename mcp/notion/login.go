package notion

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/url"
	"slices"
	"time"

	"alloy/credentials"
	"alloy/mcp"

	"github.com/modelcontextprotocol/go-sdk/oauthex"
	"golang.org/x/oauth2"
)

func (m *manager) login(ctx context.Context, options mcp.LoginOptions) error {
	if _, present, err := m.environmentAuth(); present {
		if err == nil {
			m.output("Notion: using server-only NOTION_MCP_TOKEN (syntax checked; remote access is not verified).")
		}

		return err
	}

	if m.store == nil {
		return errors.New("Notion MCP requires an explicit credential store")
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	return m.store.WithRecord(ctx, func(record credentials.Record) error {
		saved, err := m.load(record)
		if err != nil {
			return err
		}

		if saved.Token != nil {
			if !saved.Token.Valid() {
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

			if saved.Token != nil {
				active, err := m.active(ctx, saved)
				if err != nil {
					return err
				}

				if active {
					m.output("Notion: saved credentials are ready (verified with Notion).")
					return nil
				}

				saved.Token = nil
				if err := save(record, saved); err != nil {
					return err
				}
			}
		}

		if options.Method != "" && options.Method != "browser" {
			return errors.New("Notion supports browser login; alternatively set NOTION_MCP_TOKEN from the workspace's MCP token setup: https://developers.notion.com/guides/mcp/get-started-with-mcp")
		}

		return m.browserLogin(ctx, record, saved)
	})
}

func (m *manager) browserLogin(ctx context.Context, record credentials.Record, saved *savedConnection) error {
	metadata, err := oauthex.GetAuthServerMeta(ctx, m.origin+"/.well-known/oauth-authorization-server", m.origin, m.client)
	if err != nil || metadata == nil || !slices.Contains(metadata.CodeChallengeMethodsSupported, "S256") ||
		!m.sameOrigin(metadata.AuthorizationEndpoint) || !m.sameOrigin(metadata.TokenEndpoint) ||
		!slices.Contains(metadata.TokenEndpointAuthMethodsSupported, "none") {
		return errors.New("cannot verify Notion OAuth metadata and public-client PKCE support")
	}

	resource, err := oauthex.GetProtectedResourceMetadata(ctx, m.origin+"/.well-known/oauth-protected-resource/mcp", m.endpoint, m.client)
	if err != nil || resource == nil || resource.Resource != m.endpoint || !slices.Contains(resource.AuthorizationServers, m.origin) {
		return errors.New("cannot verify Notion MCP resource metadata")
	}

	address := "127.0.0.1:0"

	if saved.Config.RedirectURL != "" {
		u, _ := url.Parse(saved.Config.RedirectURL)
		address = u.Host
	}

	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", address)
	if err != nil {
		return errors.New("cannot bind Notion login callback; free the saved loopback port and retry")
	}
	defer listener.Close()

	if saved.Config.ClientID == "" {
		if !m.sameOrigin(metadata.RegistrationEndpoint) {
			return errors.New("Notion OAuth registration endpoint is outside the approved origin")
		}

		redirect := "http://" + listener.Addr().String() + "/oauth/callback"

		registration, err := oauthex.RegisterClient(ctx, metadata.RegistrationEndpoint, &oauthex.ClientRegistrationMetadata{
			ClientName: "Alloy", RedirectURIs: []string{redirect}, GrantTypes: []string{"authorization_code", "refresh_token"},
			ResponseTypes: []string{"code"}, TokenEndpointAuthMethod: "none", Scope: "default",
			ApplicationType: "native",
		}, m.client)
		if err != nil || registration.ClientID == "" || registration.ClientSecret != "" || registration.TokenEndpointAuthMethod != "none" {
			return errors.New("Notion public OAuth client registration failed")
		}

		saved.Config = oauth2.Config{
			ClientID: registration.ClientID, RedirectURL: redirect, Scopes: []string{"default"},
			Endpoint: oauth2.Endpoint{AuthURL: metadata.AuthorizationEndpoint, TokenURL: metadata.TokenEndpoint, AuthStyle: oauth2.AuthStyleInParams},
		}
		// Retain the client registration even if the user cancels consent.
		if err := save(record, saved); err != nil {
			return err
		}
	}

	state, verifier := rand.Text(), oauth2.GenerateVerifier()
	link := saved.Config.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("resource", m.endpoint))

	code, err := m.authorize(ctx, listener, state, link, metadata.AuthorizationResponseIssParameterSupported)
	if err != nil {
		return err
	}

	clientCtx := context.WithValue(ctx, oauth2.HTTPClient, m.client)

	token, err := saved.Config.Exchange(clientCtx, code, oauth2.VerifierOption(verifier), oauth2.SetAuthURLParam("resource", m.endpoint))
	if err != nil || !validToken(token) || token.RefreshToken == "" || token.Expiry.IsZero() {
		return errors.New("Notion OAuth exchange failed or omitted usable refresh credentials")
	}

	userID, _ := token.Extra("user_id").(string)

	workspaceID, _ := token.Extra("workspace_id").(string)
	if saved.UserID != "" && userID != saved.UserID || saved.WorkspaceID != "" && workspaceID != saved.WorkspaceID {
		return errors.New("Notion account/workspace changed; use a separate credential namespace instead")
	}

	saved.Token, saved.UserID, saved.WorkspaceID = token, userID, workspaceID
	if err := save(record, saved); err != nil {
		return err
	}

	m.output("Notion: browser authorization saved securely. The connection grants access to the workspace's available MCP operations.")

	return nil
}
