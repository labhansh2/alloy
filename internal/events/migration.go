package events

import (
	"context"
	"database/sql"
	"errors"
)

type LegacySubscription struct {
	Owner, Name, Subject string
}

// Migrate requires the exact inventory of a stopped legacy store. Normal
// opens never supply an attribution, even if only one client is registered.
func Migrate(ctx context.Context, path string, owners map[LegacySubscription]string) error {
	if len(owners) == 0 {
		return errors.New("legacy event migration requires explicit owners")
	}

	store, err := open(ctx, path, owners)
	if err != nil {
		return err
	}

	return store.Close()
}

func upgrade(ctx context.Context, tx *sql.Tx, owners map[LegacySubscription]string) error {
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}

	switch version {
	case 1:
		if owners != nil {
			return errors.New("event store already migrated")
		}

		return nil
	case 0:
		// New databases and existing unversioned stores start with the same schema.
		if _, err := tx.ExecContext(ctx, schemaV0); err != nil {
			return err
		}
	default:
		return errors.New("unsupported event store version")
	}

	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM subscriptions").Scan(&count); err != nil {
		return err
	}

	if count != len(owners) {
		return errors.New("legacy event subscriptions require explicit attribution for every inbox via server.MigrateEventStore")
	}

	// Reject dangling deliveries before a new key could accidentally adopt one.
	var broken int
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_foreign_key_check)").Scan(&broken); err != nil {
		return err
	}

	if broken != 0 {
		return errors.New("inconsistent legacy event store")
	}

	if _, err := tx.ExecContext(ctx, "PRAGMA defer_foreign_keys = ON"); err != nil {
		return err
	}

	for sub, key := range owners {
		result, err := tx.ExecContext(ctx, `UPDATE subscriptions SET owner=? WHERE owner=? AND name=? AND subject=?`, key, sub.Owner, sub.Name, sub.Subject)
		if err != nil {
			return err
		}

		changed, err := result.RowsAffected()
		if err != nil {
			return err
		}

		if changed != 1 {
			return errors.New("legacy subscription attribution does not match store")
		}

		if _, err := tx.ExecContext(ctx, `UPDATE deliveries SET owner=? WHERE owner=? AND subscription=?`, key, sub.Owner, sub.Name); err != nil {
			return err
		}
	}

	// Renaming both columns also prevents an old writer inserting bare names.
	_, err := tx.ExecContext(ctx, `
		ALTER TABLE subscriptions RENAME COLUMN owner TO owner_key;
		ALTER TABLE deliveries RENAME COLUMN owner TO owner_key;
		PRAGMA user_version = 1;`)

	return err
}
