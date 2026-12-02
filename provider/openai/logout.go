package openai

import (
	"context"

	"alloy/internal/credentialstore"
)

// Logout removes the selected local account's saved credentials, not its shared
// encryption key. It does not revoke upstream tokens or clear environment keys.
func Logout(ctx context.Context, options ...Option) error {
	s := settings{account: "default"}
	for _, option := range options {
		option(&s)
	}

	store, err := newStore(s.account)
	if err != nil {
		return err
	}

	return store.backend.WithRecord(ctx, func(record *credentialstore.Record) error { return record.Delete() })
}
