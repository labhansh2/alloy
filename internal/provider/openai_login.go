package provider

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	upstream "alloy/internal/http"
	"golang.org/x/oauth2"
)

const planScopes = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"

func (m *OpenAI) Login(ctx context.Context, method string) error {
	if method != "" && method != "browser" && method != "token" {
		return errors.New("OpenAI login method must be browser or token")
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	if err := m.ensureStore(); err != nil {
		return err
	}

	return m.store.locked(ctx, func(record credentialRecord) error {
		if method == "token" {
			key, err := m.secret()
			if err != nil {
				return err
			}

			if err := saveAPIKey(ctx, record, key); err != nil {
				return err
			}

			m.output("OpenAI API key saved securely. API usage is billed separately from ChatGPT plans.")

			return nil
		}

		return m.browserLogin(ctx, record)
	})
}

func (m *OpenAI) browserLogin(ctx context.Context, record credentialRecord) error {
	previous, err := record.load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("existing OpenAI credentials could not be read; refusing to overwrite them")
	}

	hostID, err := record.hostID()
	if err != nil {
		return err
	}

	clientID := "dynamic_agent_client"
	if previous != nil && previous.Mode == "browser" {
		clientID = previous.ClientID
	}

	state, nonce, verifier := rand.Text(), rand.Text(), oauth2.GenerateVerifier()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return errors.New("cannot start OpenAI login callback")
	}
	defer listener.Close()

	redirect := "http://" + listener.Addr().String() + "/auth/callback"
	config := oauth2.Config{
		ClientID: clientID, RedirectURL: redirect, Endpoint: m.endpoint,
		Scopes: strings.Fields(planScopes),
	}

	options := []oauth2.AuthCodeOption{
		oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("nonce", nonce),
		oauth2.SetAuthURLParam("resource", apiURL), oauth2.SetAuthURLParam("ext_agent_host_id", hostID),
	}
	if clientID == "dynamic_agent_client" {
		options = append(options, oauth2.SetAuthURLParam("agent_name_hint", "Alloy"))
	}

	// Do not put retained ID tokens in displayed/logged authorization URLs.
	authorizeURL := config.AuthCodeURL(state, options...)

	values, err := upstream.Authorize(ctx, listener, "/auth/callback", state, func(ctx context.Context) {
		m.output("Continue with ChatGPT to authorize eligible plan usage for this local Alloy account. This is separate from API-key billing.")
		m.output("Authorize in your browser: " + authorizeURL)

		browserCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()

		if err := m.open(browserCtx, authorizeURL); err != nil {
			m.output("Could not open a browser automatically; open the authorization link above on this machine.")
		}
	}, func(query url.Values) error {
		issued := query.Get("client_id")
		if len(query["client_id"]) > 1 ||
			(clientID == "dynamic_agent_client" && (issued == "" || issued == "dynamic_agent_client")) ||
			(clientID != "dynamic_agent_client" && issued != "" && issued != clientID) {
			return errors.New("OpenAI authorization returned an unexpected client identity")
		}

		return nil
	})
	if err != nil {
		return err
	}

	if issued := values.Get("client_id"); issued != "" {
		config.ClientID = issued
	}

	token, err := upstream.Exchange(ctx, m.client, config, values.Get("code"), verifier, oauth2.SetAuthURLParam("resource", apiURL))
	if err != nil {
		return errors.New("OpenAI code exchange failed; retry the server's explicit login flow")
	}

	idToken, _ := token.Extra("id_token").(string)
	scopes, _ := token.Extra("scope").(string)

	subject, email, err := m.verify(ctx, idToken, config.ClientID, nonce, token.AccessToken)
	if err != nil || !hasPlanScopes(scopes) || token.AccessToken == "" || token.RefreshToken == "" || !token.Expiry.After(time.Now()) {
		return errors.New("OpenAI identity, expiry, or plan-usage scopes could not be verified; no credentials changed")
	}

	if previous != nil && previous.Mode == "browser" && previous.Subject != subject {
		return errors.New("ChatGPT account changed; choose a different WithAccount label instead of overwriting this account")
	}

	saved := &credential{Mode: "browser", ClientID: config.ClientID, Subject: subject, Email: email, IDToken: idToken, Scopes: scopes, Token: token}

	if err := ctx.Err(); err != nil {
		return err
	}

	if err := record.save(saved); err != nil {
		return err
	}

	m.output("ChatGPT authorization saved securely for account " + m.account + ". Review app access and limits at https://chatgpt.com/settings/usage")

	return nil
}

func (m *OpenAI) verify(ctx context.Context, raw, clientID, nonce, accessToken string) (string, string, error) {
	return upstream.VerifyIdentity(ctx, m.client, m.issuer, raw, clientID, nonce, accessToken)
}

func (m *OpenAI) refresh(ctx context.Context, record credentialRecord, saved *credential) error {
	renewed, err := upstream.Refresh(ctx, m.client, m.endpoint.TokenURL, saved.ClientID, apiURL, saved.Token.RefreshToken, upstream.RefreshPolicy{RequireExpiry: true, MaxLifetime: 365 * 24 * time.Hour})
	if err != nil {
		return err
	}

	next := *saved

	next.Token = renewed.Token

	if renewed.Scope != nil {
		next.Scopes = *renewed.Scope
	}

	if renewed.IDToken != "" {
		subject, email, err := m.verify(ctx, renewed.IDToken, saved.ClientID, "", renewed.Token.AccessToken)
		if err != nil || subject != saved.Subject {
			return errors.New("OpenAI refresh changed account identity; reauthenticate on the server")
		}

		next.IDToken, next.Email = renewed.IDToken, email
	}

	if err := record.save(&next); err != nil {
		return err
	}

	if !hasPlanScopes(next.Scopes) {
		return errLoginRequired
	}

	*saved = next

	return nil
}
