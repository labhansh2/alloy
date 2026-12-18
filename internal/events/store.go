// Package events owns the durable, single-server event store.
package events

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"alloy/internal/wire"

	"github.com/gofrs/flock"
	_ "modernc.org/sqlite"
)

type Delivery struct {
	Owner, Subscription, State string
	Attempts                   int
	UpdatedAt                  time.Time
}

type Record struct {
	Event      wire.Event
	Deliveries []Delivery
}

var (
	ErrSubjectConflict     = errors.New("subscription already bound to a different subject")
	ErrSubscriptionMissing = errors.New("subscription does not exist")
	ErrLeaseLost           = errors.New("delivery lease is no longer active")
)

type Store struct {
	db   *sql.DB
	lock *flock.Flock
}

const schemaV0 = `
CREATE TABLE IF NOT EXISTS subscriptions (
	owner TEXT NOT NULL,
	name TEXT NOT NULL,
	subject TEXT NOT NULL,
	PRIMARY KEY (owner, name)
);
CREATE INDEX IF NOT EXISTS subscriptions_subject ON subscriptions(subject);
CREATE TABLE IF NOT EXISTS events (
	sequence INTEGER PRIMARY KEY,
	id TEXT NOT NULL UNIQUE,
	subject TEXT NOT NULL,
	producer TEXT NOT NULL,
	correlation_id TEXT NOT NULL,
	causation_id TEXT NOT NULL,
	published_at INTEGER NOT NULL,
	payload BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS deliveries (
	owner TEXT NOT NULL,
	subscription TEXT NOT NULL,
	event_sequence INTEGER NOT NULL REFERENCES events(sequence),
	state TEXT NOT NULL DEFAULT 'pending',
	attempts INTEGER NOT NULL DEFAULT 0,
	failures INTEGER NOT NULL DEFAULT 0,
	available_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	lease TEXT NOT NULL DEFAULT '',
	lease_until INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (owner, subscription, event_sequence),
	FOREIGN KEY (owner, subscription) REFERENCES subscriptions(owner, name)
);
CREATE INDEX IF NOT EXISTS deliveries_pending
	ON deliveries(owner, subscription, available_at, event_sequence) WHERE state = 'pending';
CREATE UNIQUE INDEX IF NOT EXISTS deliveries_running
	ON deliveries(owner, subscription) WHERE state = 'running';
CREATE INDEX IF NOT EXISTS deliveries_by_event ON deliveries(event_sequence);
`

// Open exclusively owns this database until Close. The lock prevents a second
// server from recovering deliveries that are still running on the first.
func Open(ctx context.Context, path string) (*Store, error) {
	return open(ctx, path, nil)
}

func open(ctx context.Context, path string, owners map[LegacySubscription]string) (*Store, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}

	flags := os.O_WRONLY
	if owners == nil {
		flags |= os.O_CREATE
	}

	file, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		return nil, err
	}

	if err := file.Close(); err != nil {
		return nil, err
	}

	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}

	lock := flock.New(path+".lock", flock.SetPermissions(0600))

	locked, err := lock.TryLock()
	if err != nil {
		return nil, err
	}

	if !locked {
		return nil, errors.New("event store is already in use by another server")
	}

	uriPath := filepath.ToSlash(path)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}

	dsn := url.URL{Scheme: "file", Path: uriPath, RawQuery: "_pragma=busy_timeout(3000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)"}

	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, errors.Join(err, lock.Close())
	}

	db.SetMaxOpenConns(1)
	store := &Store{db: db, lock: lock}

	if err := store.initialize(ctx, owners); err != nil {
		return nil, errors.Join(err, store.Close())
	}

	return store, nil
}

func (s *Store) Close() error {
	return errors.Join(s.db.Close(), s.lock.Close())
}

func (s *Store) initialize(ctx context.Context, owners map[LegacySubscription]string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	defer tx.Rollback()

	if err := upgrade(ctx, tx, owners); err != nil {
		return err
	}

	// An interrupted invocation did not report a handler failure.
	now := time.Now().UnixNano()
	if _, err := tx.ExecContext(ctx, `
		UPDATE deliveries SET state = 'pending', available_at = ?, updated_at = ?, lease = '', lease_until = 0
		WHERE state = 'running'`, now, now); err != nil {
		return err
	}

	return tx.Commit()
}

func (s *Store) Publish(ctx context.Context, event wire.Event) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	defer tx.Rollback()

	now := event.PublishedAt.UnixNano()

	result, err := tx.ExecContext(ctx, `
		INSERT INTO events (id, subject, producer, correlation_id, causation_id, published_at, payload)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, event.ID, event.Subject, event.Producer, event.CorrelationID, event.CausationID, now, []byte(event.Payload))
	if err != nil {
		return err
	}

	sequence, err := result.LastInsertId()
	if err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO deliveries (owner_key, subscription, event_sequence, available_at, updated_at)
		SELECT owner_key, name, ?, ?, ? FROM subscriptions WHERE subject = ?`, sequence, now, now, event.Subject); err != nil {
		return err
	}

	return tx.Commit()
}

// Subscribe persists a client-owned subscription with no historical backfill.
func (s *Store) Subscribe(ctx context.Context, owner string, sub wire.Subscription) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO subscriptions (owner_key, name, subject) VALUES (?, ?, ?)
		ON CONFLICT(owner_key, name) DO NOTHING`, owner, sub.Name, sub.Subject)
	if err != nil {
		return err
	}

	return subscriptionMatches(ctx, s.db, owner, sub)
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func subscriptionMatches(ctx context.Context, db queryer, owner string, sub wire.Subscription) error {
	var subject string

	err := db.QueryRowContext(ctx, "SELECT subject FROM subscriptions WHERE owner_key = ? AND name = ?", owner, sub.Name).Scan(&subject)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSubscriptionMissing
	}

	if err != nil {
		return err
	}

	if subject != sub.Subject {
		return ErrSubjectConflict
	}

	return nil
}

// Claim grants at most one active lease per subscription. next is the first
// possible retry or lease expiration when no work can be claimed immediately.
func (s *Store) Claim(ctx context.Context, owner string, sub wire.Subscription) (work *wire.LeasedEvent, next time.Time, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer tx.Rollback()

	if err := subscriptionMatches(ctx, tx, owner, sub); err != nil {
		return nil, time.Time{}, err
	}

	now := time.Now()

	var activeUntil int64

	err = tx.QueryRowContext(ctx, `
		SELECT lease_until FROM deliveries WHERE owner_key = ? AND subscription = ? AND state = 'running'`,
		owner, sub.Name).Scan(&activeUntil)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, err
	}

	if activeUntil > now.UnixNano() {
		return nil, time.Unix(0, activeUntil), nil
	}

	if activeUntil != 0 {
		_, err := tx.ExecContext(ctx, `
			UPDATE deliveries SET state = 'pending', updated_at = ?, lease = '', lease_until = 0
			WHERE owner_key = ? AND subscription = ? AND state = 'running'`, now.UnixNano(), owner, sub.Name)
		if err != nil {
			return nil, time.Time{}, err
		}
	}

	var sequence, available, published int64

	work = &wire.LeasedEvent{}
	event := &work.Event

	err = tx.QueryRowContext(ctx, `
		SELECT e.sequence, e.id, e.subject, e.producer, e.correlation_id, e.causation_id,
		       e.published_at, e.payload, d.available_at
		FROM deliveries d JOIN events e ON e.sequence = d.event_sequence
		WHERE d.owner_key = ? AND d.subscription = ? AND d.state = 'pending'
		ORDER BY d.available_at, d.event_sequence LIMIT 1`, owner, sub.Name).
		Scan(&sequence, &event.ID, &event.Subject, &event.Producer, &event.CorrelationID, &event.CausationID,
			&published, &event.Payload, &available)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, tx.Commit()
	}

	if err != nil {
		return nil, time.Time{}, err
	}

	if available > now.UnixNano() {
		return nil, time.Unix(0, available), tx.Commit()
	}

	event.PublishedAt = time.Unix(0, published).UTC()
	work.Lease = rand.Text()
	work.ExpiresAt = now.Add(wire.LeaseDuration).UTC()

	_, err = tx.ExecContext(ctx, `
		UPDATE deliveries
		SET state = 'running', attempts = attempts + 1, updated_at = ?, lease = ?, lease_until = ?
		WHERE owner_key = ? AND subscription = ? AND event_sequence = ?`,
		now.UnixNano(), work.Lease, work.ExpiresAt.UnixNano(), owner, sub.Name, sequence)
	if err != nil {
		return nil, time.Time{}, err
	}

	return work, time.Time{}, tx.Commit()
}

func (s *Store) Finish(ctx context.Context, owner string, request wire.FinishRequest) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := subscriptionMatches(ctx, tx, owner, request.Subscription); err != nil {
		return err
	}

	now := time.Now()

	var (
		sequence int64
		failures int
	)

	err = tx.QueryRowContext(ctx, `
		SELECT event_sequence, failures FROM deliveries
		WHERE owner_key = ? AND subscription = ? AND state = 'running' AND lease = ? AND lease_until > ?`,
		owner, request.Name, request.Lease, now.UnixNano()).Scan(&sequence, &failures)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrLeaseLost
	}

	if err != nil {
		return err
	}

	state, retryAt := "pending", now

	switch request.Outcome {
	case wire.Ack:
		state = "acknowledged"
	case wire.Fail:
		failures++
		if failures >= 3 {
			state = "failed"
		} else {
			retryAt = now.Add(time.Second << (failures - 1))
		}
	case wire.Release:
	default:
		return errors.New("invalid delivery outcome")
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE deliveries SET state = ?, failures = ?, available_at = ?, updated_at = ?, lease = '', lease_until = 0
		WHERE owner_key = ? AND subscription = ? AND event_sequence = ?`,
		state, failures, retryAt.UnixNano(), now.UnixNano(), owner, request.Name, sequence)
	if err != nil {
		return err
	}

	return tx.Commit()
}

func (s *Store) History(ctx context.Context, limit int) ([]Record, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.sequence, e.id, e.subject, e.producer, e.correlation_id, e.causation_id,
		       e.published_at, e.payload, d.owner_key, d.subscription, d.state, d.attempts, d.updated_at
		FROM (SELECT * FROM events ORDER BY sequence DESC LIMIT ?) e
		LEFT JOIN deliveries d ON e.sequence = d.event_sequence
		ORDER BY e.sequence DESC, d.owner_key, d.subscription`, limit)
	if err != nil {
		return nil, err
	}

	defer rows.Close()

	var (
		records      []Record
		lastSequence int64
	)

	for rows.Next() {
		var (
			event                      wire.Event
			sequence, published        int64
			owner, subscription, state sql.NullString
			attempts, updated          sql.NullInt64
		)

		if err := rows.Scan(&sequence, &event.ID, &event.Subject, &event.Producer, &event.CorrelationID,
			&event.CausationID, &published, &event.Payload, &owner, &subscription, &state, &attempts, &updated); err != nil {
			return nil, err
		}

		if sequence != lastSequence {
			event.PublishedAt = time.Unix(0, published).UTC()
			records = append(records, Record{Event: event})
			lastSequence = sequence
		}

		if subscription.Valid {
			record := &records[len(records)-1]
			record.Deliveries = append(record.Deliveries, Delivery{
				Owner:        owner.String,
				Subscription: subscription.String,
				State:        state.String,
				Attempts:     int(attempts.Int64),
				UpdatedAt:    time.Unix(0, updated.Int64).UTC(),
			})
		}
	}

	return records, rows.Err()
}
