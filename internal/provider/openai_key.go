package provider

import (
	"context"
	"errors"
	"os"

	upstream "alloy/internal/http"

	"golang.org/x/oauth2"
)

// LoginAPIKey saves an explicitly supplied API key in the selected encrypted
// account. Callers must use protected input, never command-line arguments.
// Like interactive token login, it refuses to overwrite a ChatGPT account.
func (m *OpenAI) LoginAPIKey(ctx context.Context, key string) error {
	if err := m.ensureStore(); err != nil {
		return err
	}

	return m.store.locked(ctx, func(record credentialRecord) error { return saveAPIKey(ctx, record, key) })
}

func saveAPIKey(ctx context.Context, record credentialRecord, key string) error {
	if err := upstream.ValidateToken(key); err != nil {
		return err
	}

	previous, err := record.load()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("existing OpenAI credentials cannot be read; refusing to overwrite them")
	}

	if previous != nil && previous.Mode == "browser" {
		return errors.New("this account uses ChatGPT login; use another WithAccount label for an API key")
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	return record.save(&credential{Mode: "token", Token: &oauth2.Token{AccessToken: key, TokenType: "Bearer"}})
}
