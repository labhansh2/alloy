package notion

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"alloy/credentials"
	"alloy/provider"

	"golang.org/x/oauth2"
)

type savedConnection struct {
	Config      oauth2.Config `json:"config"`
	Token       *oauth2.Token `json:"token,omitempty"`
	UserID      string        `json:"user_id,omitempty"`
	WorkspaceID string        `json:"workspace_id,omitempty"`
}

func (m *manager) load(record credentials.Record) (*savedConnection, error) {
	data, err := record.Load()
	if errors.Is(err, os.ErrNotExist) {
		return &savedConnection{}, nil
	}

	if err != nil {
		return nil, errors.New("cannot read Notion MCP credentials")
	}

	var saved savedConnection
	if json.Unmarshal(data, &saved) != nil || saved.Config.ClientID == "" || saved.Config.ClientSecret != "" ||
		!m.sameOrigin(saved.Config.Endpoint.AuthURL) || !m.sameOrigin(saved.Config.Endpoint.TokenURL) || !validRedirect(saved.Config.RedirectURL) ||
		len(saved.Config.Scopes) != 1 || saved.Config.Scopes[0] != "default" || saved.Config.Endpoint.AuthStyle != oauth2.AuthStyleInParams {
		return nil, errors.New("invalid Notion MCP credential record; refusing to overwrite it")
	}

	if saved.Token != nil && (!validToken(saved.Token) || saved.Token.Expiry.IsZero()) {
		return nil, errors.New("invalid saved Notion MCP token")
	}

	return &saved, nil
}

// active is an explicit-setup probe, not part of normal traffic. It lets
// -login recover a revoked access token even before its local expiry time.
func (m *manager) active(ctx context.Context, saved *savedConnection) (bool, error) {
	form := url.Values{"token": {saved.Token.AccessToken}, "client_id": {saved.Config.ClientID}}

	r, err := http.NewRequestWithContext(ctx, http.MethodPost, m.origin+"/introspect", strings.NewReader(form.Encode()))
	if err != nil {
		return false, errors.New("cannot create Notion token status request")
	}

	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response, err := m.client.Do(r)
	if err != nil {
		return false, errors.New("cannot verify Notion token status; saved credentials were not replaced")
	}
	defer response.Body.Close()

	data, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))

	var status struct {
		Active      *bool  `json:"active"`
		ClientID    string `json:"client_id"`
		UserID      string `json:"user_id"`
		WorkspaceID string `json:"workspace_id"`
	}
	if err != nil || len(data) > 1<<20 || response.StatusCode != http.StatusOK || json.Unmarshal(data, &status) != nil || status.Active == nil {
		return false, errors.New("cannot verify Notion token status; saved credentials were not replaced")
	}

	if status.ClientID != "" && status.ClientID != saved.Config.ClientID ||
		status.UserID != "" && saved.UserID != "" && status.UserID != saved.UserID ||
		status.WorkspaceID != "" && saved.WorkspaceID != "" && status.WorkspaceID != saved.WorkspaceID {
		return false, errors.New("Notion token status returned an unexpected client or workspace identity")
	}

	return *status.Active, nil
}

func save(record credentials.Record, saved *savedConnection) error {
	data, err := json.Marshal(saved)
	if err != nil {
		return errors.New("cannot encode Notion MCP credentials")
	}

	if err := record.Save(data); err != nil {
		return errors.New("cannot securely save Notion MCP credentials")
	}

	return nil
}

func validToken(token *oauth2.Token) bool {
	if token == nil || token.AccessToken == "" || !strings.EqualFold(token.TokenType, "Bearer") {
		return false
	}

	_, err := provider.BearerToken(token.AccessToken)

	return err == nil
}

func (m *manager) token(ctx context.Context) (string, error) {
	if m.store == nil {
		return "", errors.New("Notion MCP requires an explicit credential store")
	}

	var (
		value         string
		terminalError error
	)

	err := m.store.WithRecord(ctx, func(record credentials.Record) error {
		saved, err := m.load(record)
		if err != nil {
			return err
		}

		if saved.Token == nil {
			return errors.New(setupGuidance)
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

				terminalError = errors.New(setupGuidance)

				return nil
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

	return value, terminalError
}

// refresh runs only while the credential record is locked, including saving
// rotating tokens before releasing that lock. invalid_grant is terminal.
func (m *manager) refresh(ctx context.Context, saved *savedConnection) (bool, error) {
	if saved.Token.RefreshToken == "" {
		return true, errors.New(setupGuidance)
	}

	form := url.Values{
		"grant_type": {"refresh_token"}, "client_id": {saved.Config.ClientID},
		"refresh_token": {saved.Token.RefreshToken}, "resource": {m.endpoint},
	}

	r, err := http.NewRequestWithContext(ctx, http.MethodPost, saved.Config.Endpoint.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return false, errors.New("cannot create Notion MCP refresh request")
	}

	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response, err := m.client.Do(r)
	if err != nil {
		return false, errors.New("Notion MCP token refresh failed")
	}
	defer response.Body.Close()

	data, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return false, errors.New("invalid Notion MCP refresh response")
	}

	var result struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
		Error        string `json:"error"`
	}
	if json.Unmarshal(data, &result) != nil {
		return false, errors.New("invalid Notion MCP refresh response")
	}

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return result.Error == "invalid_grant", errors.New("Notion MCP refresh failed; explicit login may be required")
	}

	if result.RefreshToken == "" {
		result.RefreshToken = saved.Token.RefreshToken
	}

	token := &oauth2.Token{AccessToken: result.AccessToken, RefreshToken: result.RefreshToken, TokenType: result.TokenType}
	if !validToken(token) || result.ExpiresIn <= 0 || result.ExpiresIn > 366*24*60*60 {
		return false, errors.New("invalid Notion MCP refreshed token")
	}

	token.Expiry = time.Now().Add(time.Duration(result.ExpiresIn) * time.Second)
	saved.Token = token

	return false, nil
}

func (m *manager) sameOrigin(value string) bool {
	u, err := url.Parse(value)
	origin, _ := url.Parse(m.origin)

	return err == nil && u.Scheme == origin.Scheme && u.Host == origin.Host && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}
