package server

import (
	"context"
	"errors"

	"alloy/internal/events"
	"alloy/internal/nodesession"
)

// LegacySubscription identifies one unversioned inbox by its original fields.
type LegacySubscription struct {
	Owner, Name, Subject string
}

// MigrateEventStore attributes every legacy subscription and its deliveries
// to either "local" or "scoped", retaining the original name in that domain.
// Stop the server and verify each inbox's provenance before calling.
func MigrateEventStore(ctx context.Context, path string, domains map[LegacySubscription]string) error {
	owners := make(map[events.LegacySubscription]string, len(domains))
	for sub, domain := range domains {
		if err := nodesession.ValidateName(sub.Owner); err != nil {
			return err
		}

		if domain != localDomain && domain != scopedDomain {
			return errors.New("legacy event domain must be local or scoped")
		}

		owners[events.LegacySubscription(sub)] = ownerKey(domain, sub.Owner)
	}

	return events.Migrate(ctx, path, owners)
}
