package http

import (
	"context"
	"errors"
	"net/http"
	"os"

	"alloy/credentials"
)

// Key manages one persisted header credential. It has no environment fallback,
// cached secret, prompts, or network verification. Records remain raw key bytes
// for compatibility with existing managed Anthropic/Gemini credentials.
type Key struct {
	store  credentials.Store
	header string
}

func NewKey(store credentials.Store, header string) (*Key, error) {
	if store == nil {
		return nil, errors.New("API key requires a credential store")
	}

	if _, err := APIKey(header, "validation"); err != nil {
		return nil, err
	}

	return &Key{store: store, header: header}, nil
}

func (k *Key) Login(ctx context.Context, value string) error {
	if err := ValidateToken(value); err != nil {
		return err
	}

	return k.store.WithRecord(ctx, func(record credentials.Record) error {
		if err := ctx.Err(); err != nil {
			return err
		}

		return record.Save([]byte(value))
	})
}

func (k *Key) load(ctx context.Context) (string, error) {
	var value string

	err := k.store.WithRecord(ctx, func(record credentials.Record) error {
		data, err := record.Load()
		if errors.Is(err, os.ErrNotExist) {
			return ErrLoginRequired
		}

		if err != nil {
			return ErrUnavailable
		}

		value = string(data)
		if ValidateToken(value) != nil {
			return ErrLoginRequired
		}

		return nil
	})

	return value, err
}

func (k *Key) Check(ctx context.Context) error {
	_, err := k.load(ctx)
	return err
}

func (k *Key) Authenticate(r *http.Request) error {
	value, err := k.load(r.Context())
	if err != nil {
		return err
	}

	r.Header.Set(k.header, value)

	return nil
}

// Logout deletes local authority, not the remote API key itself.
func (k *Key) Logout(ctx context.Context) error { return credentials.Delete(ctx, k.store) }
