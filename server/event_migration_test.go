package server

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"alloy/internal/events"
	"alloy/internal/wire"
)

func TestLegacyEventRecovery(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "legacy.sqlite")

	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	exec := func(query string) {
		t.Helper()

		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	exec(`
		CREATE TABLE subscriptions(owner TEXT NOT NULL, name TEXT NOT NULL, subject TEXT NOT NULL, PRIMARY KEY(owner,name));
		CREATE TABLE events(sequence INTEGER PRIMARY KEY,id TEXT NOT NULL UNIQUE,subject TEXT NOT NULL,producer TEXT NOT NULL,correlation_id TEXT NOT NULL,causation_id TEXT NOT NULL,published_at INTEGER NOT NULL,payload BLOB NOT NULL);
		CREATE TABLE deliveries(owner TEXT NOT NULL,subscription TEXT NOT NULL,event_sequence INTEGER NOT NULL REFERENCES events(sequence),state TEXT NOT NULL DEFAULT 'pending',attempts INTEGER NOT NULL DEFAULT 0,failures INTEGER NOT NULL DEFAULT 0,available_at INTEGER NOT NULL,updated_at INTEGER NOT NULL,lease TEXT NOT NULL DEFAULT '',lease_until INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(owner,subscription,event_sequence),FOREIGN KEY(owner,subscription) REFERENCES subscriptions(owner,name));
		INSERT INTO subscriptions VALUES ('worker','a','jobs'),('worker','b','jobs');
		INSERT INTO events VALUES (1,'event','jobs','worker','correlation','cause',1,x'31');
		INSERT INTO deliveries VALUES ('worker','a',1,'running',2,1,3,4,'old',9223372036854775807),('worker','b',1,'pending',0,0,3,4,'',0);
 `)

	unchanged := func() {
		t.Helper()

		var ok bool

		err := db.QueryRowContext(ctx, `SELECT (SELECT user_version FROM pragma_user_version)=0 AND
		(SELECT count(*) FROM subscriptions WHERE owner='worker')=2 AND
		(SELECT count(*) FROM deliveries WHERE owner='worker')=2 AND
		EXISTS(SELECT 1 FROM deliveries WHERE state='running' AND lease='old' AND attempts=2 AND failures=1)`).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("legacy state changed: %v", err)
		}
	}

	if store, err := events.Open(ctx, path); err == nil {
		store.Close()
		t.Fatal("implicit migration")
	} else if !strings.Contains(err.Error(), "MigrateEventStore") {
		t.Fatal(err)
	}

	unchanged()

	a := LegacySubscription{"worker", "a", "jobs"}

	b := LegacySubscription{"worker", "b", "jobs"}
	for _, invalid := range []map[LegacySubscription]string{
		{a: "local"},
		{a: "unknown", b: "scoped"},
		{a: "local", {"worker", "b", "other"}: "scoped"},
	} {
		if err := MigrateEventStore(ctx, path, invalid); err == nil {
			t.Fatal("invalid attribution accepted")
		}

		unchanged()
	}

	owners := map[LegacySubscription]string{a: "scoped", b: "local"}

	exec(`CREATE TRIGGER interrupt BEFORE UPDATE OF state ON deliveries BEGIN SELECT RAISE(ABORT,'injected failure'); END;`)

	if err := MigrateEventStore(ctx, path, owners); err == nil || !strings.Contains(err.Error(), "injected failure") {
		t.Fatalf("expected rollback: %v", err)
	}

	unchanged()
	exec("DROP TRIGGER interrupt")

	if err := MigrateEventStore(ctx, path, owners); err != nil {
		t.Fatal(err)
	}

	if err := MigrateEventStore(ctx, path, owners); err == nil {
		t.Fatal("repeat attribution accepted")
	}

	store, err := events.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	history, err := store.History(ctx, 1)
	if err != nil || len(history) != 1 || len(history[0].Deliveries) != 2 {
		t.Fatalf("lost deliveries: %+v %v", history, err)
	}

	if event := history[0].Event; event.Producer != "worker" || event.ID != "event" || event.CorrelationID != "correlation" || event.CausationID != "cause" || string(event.Payload) != "1" {
		t.Fatalf("changed event: %+v", event)
	}

	if d := history[0].Deliveries[1]; d.Owner != "scoped:worker" || d.State != "pending" || d.Attempts != 2 {
		t.Fatalf("lost lease history: %+v", d)
	}

	for _, tc := range []struct{ name, owner, other string }{
		{"a", "scoped:worker", "local:worker"}, {"b", "local:worker", "scoped:worker"},
	} {
		sub := wire.Subscription{Name: tc.name, Subject: "jobs"}
		if _, _, err := store.Claim(ctx, tc.other, sub); !errors.Is(err, events.ErrSubscriptionMissing) {
			t.Fatalf("wrong owner: %v", err)
		}

		work, _, err := store.Claim(ctx, tc.owner, sub)
		if err != nil || work == nil || work.Lease == "old" {
			t.Fatalf("reclaim: %+v %v", work, err)
		}

		finish := wire.FinishRequest{Subscription: sub, Outcome: wire.Ack, Lease: "old"}
		if err := store.Finish(ctx, tc.owner, finish); !errors.Is(err, events.ErrLeaseLost) {
			t.Fatalf("stale lease: %v", err)
		}

		finish.Lease = work.Lease
		if err := store.Finish(ctx, tc.owner, finish); err != nil {
			t.Fatal(err)
		}
	}
}
