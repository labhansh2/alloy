// Package provider implements server-owned provider authentication policy.
// Public provider packages map configuration and native SDK settings into it.
package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	upstream "alloy/internal/http"
	"golang.org/x/oauth2"
)

const apiURL = "https://api.openai.com/v1"

var errLoginRequired = fmt.Errorf("OpenAI authentication required; set OPENAI_API_KEY on the server or use its explicit login flow (browser for eligible ChatGPT access, token for API-key entry): %w", upstream.ErrLoginRequired)

type credential struct {
	Mode     string        `json:"mode"`
	ClientID string        `json:"client_id,omitempty"`
	Subject  string        `json:"subject,omitempty"`
	Email    string        `json:"email,omitempty"`
	IDToken  string        `json:"id_token,omitempty"`
	Scopes   string        `json:"scopes,omitempty"`
	Token    *oauth2.Token `json:"token"`
}

type credentialStore interface {
	locked(context.Context, func(credentialRecord) error) error
}

type credentialRecord interface {
	load() (*credential, error)
	save(*credential) error
	hostID() (string, error)
}

type OpenAI struct {
	mu       sync.Mutex
	store    credentialStore
	account  string
	issuer   string
	endpoint oauth2.Endpoint
	client   *http.Client
	open     func(context.Context, string) error
	output   func(string)
	secret   func() (string, error)
	getenv   func(string) string
}

// NewOpenAI constructs lazy authentication without reading credentials or opening
// sockets. Environment fallback is selected explicitly by the public adapter.
func NewOpenAI(account string, disableEnvironment bool) *OpenAI {
	getenv := os.Getenv
	if disableEnvironment {
		getenv = func(string) string { return "" }
	}

	return &OpenAI{
		account: account,
		issuer:  "https://auth.openai.com",
		endpoint: oauth2.Endpoint{
			AuthURL:   "https://auth.openai.com/api/accounts/authorize",
			TokenURL:  "https://auth.openai.com/api/accounts/oauth/token",
			AuthStyle: oauth2.AuthStyleInParams,
		},
		client: &http.Client{Transport: upstream.Origins(upstream.Transport(20*time.Second), "https://auth.openai.com"), Timeout: 20 * time.Second, CheckRedirect: upstream.RejectRedirect},
		open:   upstream.OpenBrowser, output: func(message string) { fmt.Fprintln(os.Stderr, message) },
		secret: func() (string, error) {
			return upstream.ReadSecret("OpenAI API key (hidden; stored using the OS credential store): ")
		}, getenv: getenv,
	}
}

func (m *OpenAI) ensureStore() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.store != nil {
		return nil
	}

	store, err := newStore(m.account)
	if err != nil {
		return err
	}

	m.store = store

	return nil
}

func (m *OpenAI) Check(ctx context.Context) error {
	_, err := m.accessToken(ctx)
	return err
}

func (m *OpenAI) Authenticate(r *http.Request) error {
	token, err := m.accessToken(r.Context())
	if err != nil {
		return err
	}

	r.Header.Set("Authorization", "Bearer "+token)

	return nil
}

func (m *OpenAI) accessToken(ctx context.Context) (string, error) {
	if err := m.ensureStore(); err != nil {
		return "", err
	}

	var result string

	err := m.store.locked(ctx, func(record credentialRecord) error {
		saved, err := record.load()
		if errors.Is(err, os.ErrNotExist) {
			key := m.getenv("OPENAI_API_KEY")
			if err := upstream.ValidateToken(key); err != nil {
				return errLoginRequired
			}

			result = key

			return nil
		}

		if err != nil {
			return err
		}

		if saved.Token == nil {
			return errLoginRequired
		}

		if saved.Mode == "token" {
			if err := upstream.ValidateToken(saved.Token.AccessToken); err != nil {
				return errLoginRequired
			}
		} else if saved.Mode == "browser" {
			if !hasPlanScopes(saved.Scopes) || saved.ClientID == "" || saved.Subject == "" {
				return errLoginRequired
			}

			if saved.Token.AccessToken == "" || !saved.Token.Expiry.After(time.Now().Add(time.Minute)) {
				if err := m.refresh(ctx, record, saved); err != nil {
					return err
				}
			}
		} else {
			return errLoginRequired
		}

		result = saved.Token.AccessToken

		return nil
	})

	return result, err
}

func hasPlanScopes(scopes string) bool {
	set := make(map[string]bool)
	for _, scope := range strings.Fields(scopes) {
		set[scope] = true
	}

	return set["chatgpt.tokens.use.direct"] && set["resource.invoke"]
}
