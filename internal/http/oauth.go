package http

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

var (
	ErrLoginRequired = errors.New("authentication requires explicit login")
	ErrUnavailable   = errors.New("authentication temporarily unavailable")
)

// Renewal carries the optional scope assertion for the adapter to validate.
// It must be persisted under the same lock used to load the previous token.
type Renewal struct {
	Token *oauth2.Token
	Scope *string
}

type RefreshPolicy struct {
	RequireExpiry   bool
	MaxLifetime     time.Duration
	RequireRotation bool
}

// Refresh performs one public-client refresh, with bounded parsing and no retry.
// Only invalid_grant and an absent refresh token signal terminal credentials.
// Neither upstream response bodies nor transport errors escape into diagnostics.
func Refresh(ctx context.Context, client *http.Client, endpoint, clientID, resource, previous string, policy RefreshPolicy) (Renewal, error) {
	if previous == "" {
		return Renewal{}, ErrLoginRequired
	}

	form := url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {previous}}
	if resource != "" {
		form.Set("resource", resource)
	}

	r, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return Renewal{}, ErrUnavailable
	}

	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	response, err := client.Do(r)
	if err != nil {
		if ctx.Err() != nil {
			return Renewal{}, ctx.Err()
		}

		return Renewal{}, ErrUnavailable
	}
	defer response.Body.Close()

	data, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return Renewal{}, ErrUnavailable
	}

	var result struct {
		AccessToken  string  `json:"access_token"`
		RefreshToken string  `json:"refresh_token"`
		TokenType    string  `json:"token_type"`
		ExpiresIn    *int64  `json:"expires_in"`
		Error        string  `json:"error"`
		Scope        *string `json:"scope"`
	}
	if json.Unmarshal(data, &result) != nil {
		return Renewal{}, ErrUnavailable
	}

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		if response.StatusCode == http.StatusBadRequest && result.Error == "invalid_grant" {
			return Renewal{}, ErrLoginRequired
		}

		return Renewal{}, ErrUnavailable
	}

	maximum := policy.MaxLifetime
	if maximum == 0 {
		maximum = 366 * 24 * time.Hour
	}

	if ValidateToken(result.AccessToken) != nil || !strings.EqualFold(result.TokenType, "Bearer") ||
		(policy.RequireExpiry && result.ExpiresIn == nil) || (result.ExpiresIn != nil && (*result.ExpiresIn <= 0 || *result.ExpiresIn > int64(maximum/time.Second))) {
		return Renewal{}, ErrUnavailable
	}

	if result.RefreshToken == "" {
		if policy.RequireRotation {
			return Renewal{}, ErrUnavailable
		}

		result.RefreshToken = previous
	} else if ValidateToken(result.RefreshToken) != nil {
		return Renewal{}, ErrUnavailable
	}

	if policy.RequireRotation && result.RefreshToken == previous {
		return Renewal{}, ErrUnavailable
	}

	token := &oauth2.Token{AccessToken: result.AccessToken, RefreshToken: result.RefreshToken, TokenType: "Bearer"}
	if result.ExpiresIn != nil {
		token.Expiry = time.Now().Add(time.Duration(*result.ExpiresIn) * time.Second)
	}

	return Renewal{Token: token, Scope: result.Scope}, nil
}

// Exchange centralizes PKCE and the injected HTTP client. The adapter validates
// token type, lifetime, and scopes before saving the result.
func Exchange(ctx context.Context, client *http.Client, config oauth2.Config, code, verifier string, options ...oauth2.AuthCodeOption) (*oauth2.Token, error) {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, client)

	options = append(options, oauth2.VerifierOption(verifier))

	token, err := config.Exchange(ctx, code, options...)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		return nil, ErrUnavailable
	}

	return token, nil
}
