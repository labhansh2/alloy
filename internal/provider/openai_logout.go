package provider

import (
	"context"

	"alloy/internal/credentialstore"
)

// Logout removes the selected local account's saved credentials, not its shared
// encryption key. It does not revoke upstream tokens or clear environment keys.
func (m *OpenAI) Logout(ctx context.Context) error {
	store, err := newStore(m.account)
	if err != nil {
		return err
	}

	return store.backend.WithRecord(ctx, func(record *credentialstore.Record) error { return record.Delete() })
}
