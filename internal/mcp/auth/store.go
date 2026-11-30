package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"alloy/credentials"
	"alloy/internal/httpauth"

	"golang.org/x/oauth2"
)

type savedConnection struct {
	Resource         string            `json:"resource"`
	Issuer           string            `json:"issuer"`
	RegisteredClient string            `json:"registered_client,omitempty"`
	Config           oauth2.Config     `json:"config"`
	Token            *oauth2.Token     `json:"token,omitempty"`
	Identity         map[string]string `json:"identity,omitempty"`
}

func (m *Manager) load(record credentials.Record) (*savedConnection, error) {
	data, err := record.Load()
	if errors.Is(err, os.ErrNotExist) {
		return &savedConnection{}, nil
	}

	if err != nil {
		return nil, errors.New("cannot read MCP OAuth credentials")
	}

	var saved savedConnection
	if json.Unmarshal(data, &saved) != nil || saved.Resource != m.endpoint {
		return nil, errors.New("invalid MCP OAuth credential record or resource mismatch; refusing to overwrite it")
	}

	issuer, err := parseURL(saved.Issuer)
	if err != nil || saved.RegisteredClient != m.config.ClientID || (m.config.Issuer != "" && saved.Issuer != m.config.Issuer) ||
		(m.config.Issuer == "" && origin(issuer) != m.resourceOrigin) || saved.Config.ClientID == "" ||
		saved.Config.ClientSecret != "" || !sameOrigin(saved.Config.Endpoint.AuthURL, origin(issuer)) ||
		!sameOrigin(saved.Config.Endpoint.TokenURL, origin(issuer)) || !validRedirect(saved.Config.RedirectURL) ||
		(m.config.ClientID != "" && (saved.Config.ClientID != m.config.ClientID || saved.Config.RedirectURL != m.config.RedirectURL)) ||
		!slices.Equal(saved.Config.Scopes, m.config.Scopes) || saved.Config.Endpoint.AuthStyle != oauth2.AuthStyleInParams {
		return nil, errors.New("MCP OAuth credential record does not match the configured client or issuer; refusing to overwrite it")
	}

	if saved.Token != nil && !validToken(saved.Token) {
		return nil, errors.New("invalid saved MCP OAuth token")
	}

	return &saved, nil
}

// active is an explicit-setup probe, not part of normal traffic. It lets
// -login recover a revoked access token even before its local expiry time.
func (m *Manager) active(ctx context.Context, saved *savedConnection) (bool, error) {
	form := url.Values{"token": {saved.Token.AccessToken}, "client_id": {saved.Config.ClientID}}

	r, err := http.NewRequestWithContext(ctx, http.MethodPost, m.config.IntrospectionURL, strings.NewReader(form.Encode()))
	if err != nil {
		return false, errors.New("cannot create MCP OAuth token status request")
	}

	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response, err := m.client.Do(r)
	if err != nil {
		return false, errors.New("cannot verify MCP OAuth token status; saved credentials were not replaced")
	}
	defer response.Body.Close()

	data, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))

	var status struct {
		Active   *bool  `json:"active"`
		ClientID string `json:"client_id"`
	}
	if err != nil || len(data) > 1<<20 || response.StatusCode != http.StatusOK || json.Unmarshal(data, &status) != nil || status.Active == nil {
		return false, errors.New("cannot verify MCP OAuth token status; saved credentials were not replaced")
	}

	if status.ClientID != "" && status.ClientID != saved.Config.ClientID {
		return false, errors.New("MCP OAuth token status returned an unexpected client identity")
	}

	var identity map[string]json.RawMessage
	if err := json.Unmarshal(data, &identity); err != nil {
		return false, errors.New("invalid MCP OAuth token status")
	}

	for field, expected := range saved.Identity {
		if raw, ok := identity[field]; ok {
			var value string
			if json.Unmarshal(raw, &value) != nil || value != expected {
				return false, errors.New("MCP OAuth token status returned an unexpected account identity")
			}
		}
	}

	return *status.Active, nil
}

func save(record credentials.Record, saved *savedConnection) error {
	data, err := json.Marshal(saved)
	if err != nil {
		return errors.New("cannot encode MCP OAuth credentials")
	}

	if err := record.Save(data); err != nil {
		return errors.New("cannot securely save MCP OAuth credentials")
	}

	return nil
}

func validToken(token *oauth2.Token) bool {
	if token == nil || token.AccessToken == "" || !strings.EqualFold(token.TokenType, "Bearer") {
		return false
	}

	return httpauth.ValidateToken(token.AccessToken) == nil
}

func (m *Manager) token(ctx context.Context) (string, error) {
	var value string

	err := m.config.Store.WithRecord(ctx, func(record credentials.Record) error {
		saved, err := m.load(record)
		if err != nil {
			return err
		}

		if saved.Token == nil {
			return errLoginRequired
		}

		if !saved.Token.Valid() {
			dead, err := m.refresh(ctx, saved)
			if err != nil {
				if !dead {
					return err
				}

				saved.Token = nil
				if err := save(record, saved); err != nil {
					return err
				}

				return errLoginRequired
			}

			if err := save(record, saved); err != nil {
				return err
			}
		}

		value = saved.Token.AccessToken

		return nil
	})
	if err != nil {
		return "", err
	}

	return value, nil
}

// refresh runs only while the credential record is locked, including saving
// rotating tokens before releasing that lock. invalid_grant is terminal.
func (m *Manager) refresh(ctx context.Context, saved *savedConnection) (bool, error) {
	if saved.Token.RefreshToken == "" {
		return true, errLoginRequired
	}

	form := url.Values{
		"grant_type": {"refresh_token"}, "client_id": {saved.Config.ClientID},
		"refresh_token": {saved.Token.RefreshToken}, "resource": {m.endpoint},
	}

	r, err := http.NewRequestWithContext(ctx, http.MethodPost, saved.Config.Endpoint.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return false, errors.New("cannot create MCP OAuth refresh request")
	}

	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response, err := m.client.Do(r)
	if err != nil {
		return false, errors.New("MCP OAuth token refresh failed")
	}
	defer response.Body.Close()

	data, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return false, errors.New("invalid MCP OAuth refresh response")
	}

	var result struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    *int64 `json:"expires_in"`
		Error        string `json:"error"`
	}
	if json.Unmarshal(data, &result) != nil {
		return false, errors.New("invalid MCP OAuth refresh response")
	}

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return result.Error == "invalid_grant", errors.New("MCP OAuth refresh failed; explicit login may be required")
	}

	if result.RefreshToken == "" {
		result.RefreshToken = saved.Token.RefreshToken
	}

	token := &oauth2.Token{AccessToken: result.AccessToken, RefreshToken: result.RefreshToken, TokenType: result.TokenType}
	if !validToken(token) || (result.ExpiresIn != nil && (*result.ExpiresIn <= 0 || *result.ExpiresIn > 366*24*60*60)) {
		return false, errors.New("invalid MCP OAuth refreshed token")
	}

	if result.ExpiresIn != nil {
		token.Expiry = time.Now().Add(time.Duration(*result.ExpiresIn) * time.Second)
	}

	saved.Token = token

	return false, nil
}
