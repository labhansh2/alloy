package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"alloy/internal/events"
	"alloy/internal/wire"

	"alloy/node"
)

const (
	requested     = "dreamer.requested.v1"
	completed     = "dreamer.completed.v1"
	watcherToken  = "watcher-token-1234567890abcdefghijk"
	dreamerToken  = "dreamer-token-1234567890abcdefghijk"
	observerToken = "observer-token-1234567890abcdefghijk"
)

func TestEventLoggerRecordsOnlyAcceptedSelectedSubjects(t *testing.T) {
	path := t.TempDir()
	srv := eventTestServer(t, filepath.Join(path, "events.sqlite"))

	file, err := os.Create(filepath.Join(path, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}

	defer file.Close()

	if err := srv.SetEventLogger(slog.New(slog.NewJSONHandler(file, nil)), requested); err != nil {
		t.Fatal(err)
	}

	runEventServer(t, srv)

	ctx := t.Context()
	watcher := eventTestNode(t, srv, watcherToken)
	dreamer := eventTestNode(t, srv, dreamerToken)

	id, err := watcher.Publish(ctx, requested, map[string]string{"text": "draft"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := dreamer.Publish(ctx, completed, "unselected"); err != nil {
		t.Fatal(err)
	}

	if _, err := dreamer.Publish(ctx, requested, "denied"); err == nil {
		t.Fatal("unauthorized event was accepted")
	}

	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}

	var recorded struct {
		Route   string
		Subject string
		EventID string          `json:"event_id"`
		Payload json.RawMessage `json:"payload"`
	}

	decoder := json.NewDecoder(file)
	if err := decoder.Decode(&recorded); err != nil {
		t.Fatal(err)
	}

	if recorded.Route != wire.PublishPath || recorded.Subject != requested ||
		recorded.EventID != id || len(recorded.Payload) != 0 {
		t.Fatalf("unexpected server log: %+v", recorded)
	}

	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		t.Fatalf("unexpected additional log entry: %v", err)
	}
}

func TestNodeEventsSurviveOfflineSubscriberAndServerRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "events #1.sqlite")
	first := eventTestServer(t, path)
	stop := runEventServer(t, first)

	watcher := eventTestNode(t, first, watcherToken)

	before, err := watcher.Publish(ctx, requested, nil)
	if err != nil {
		t.Fatal(err)
	}

	dreamer := eventTestNode(t, first, dreamerToken)
	if _, err := dreamer.Subscribe(ctx, "worker", requested); err != nil {
		t.Fatal(err)
	}

	request, err := watcher.Publish(ctx, requested, map[string]string{"source": "notion"})
	if err != nil {
		t.Fatal(err)
	}

	history := eventHistory(t, first)
	if len(history) != 2 || history[0].Event.ID != request || len(history[0].Deliveries) != 1 || history[0].Deliveries[0].State != "pending" ||
		history[1].Event.ID != before || len(history[1].Deliveries) != 0 {
		t.Fatalf("unexpected offline history: %+v", history)
	}

	store, err := first.events.OpenStore(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate an interrupted delivery that was claimed but never acknowledged.
	lease, _, err := store.Claim(ctx, "scoped:dreamer", wire.Subscription{Name: "worker", Subject: requested})
	if err != nil || lease == nil || lease.Event.ID != request {
		t.Fatalf("claim before restart: delivery=%v err=%v", lease, err)
	}

	stop()

	second := eventTestServer(t, path)
	runEventServer(t, second)

	observer := eventTestNode(t, second, observerToken)

	result, err := observer.Subscribe(ctx, "worker", completed)
	if err != nil {
		t.Fatal(err)
	}

	received := make(chan node.Event, 1)

	runEventSubscription(t, result, func(ctx context.Context, event node.Event) error {
		select {
		case received <- event:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})

	dreamer = eventTestNode(t, second, dreamerToken)

	worker, err := dreamer.Subscribe(ctx, "worker", requested)
	if err != nil {
		t.Fatal(err)
	}

	runEventSubscription(t, worker, func(ctx context.Context, event node.Event) error {
		if event.ID != request || event.Producer != "watcher" {
			t.Errorf("received unexpected request: %+v", event)
		}

		_, err := dreamer.Publish(ctx, completed, event.Payload)

		return err
	})

	select {
	case event := <-received:
		if event.Producer != "dreamer" || event.CorrelationID != request || event.CausationID != request ||
			string(event.Payload) != `{"source":"notion"}` {
			t.Fatalf("unexpected result: %+v", event)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("result was not delivered to observer")
	}

	history = waitForEventHistory(t, second, func(history []events.Record) bool {
		return len(history) == 3 && history[0].Deliveries[0].State == "acknowledged" &&
			history[1].Deliveries[0].State == "acknowledged"
	})
	if history[1].Deliveries[0].Attempts != 2 {
		t.Fatalf("interrupted delivery was not recovered: %+v", history[1])
	}
}

func TestNodeEventGrantAndSubscriptionOwnership(t *testing.T) {
	srv := eventTestServer(t, filepath.Join(t.TempDir(), "events.sqlite"))
	runEventServer(t, srv)

	ctx := t.Context()
	watcher := eventTestNode(t, srv, watcherToken)
	dreamer := eventTestNode(t, srv, dreamerToken)
	observer := eventTestNode(t, srv, observerToken)
	anonymous := eventTestNode(t, srv, "")

	if _, err := anonymous.Publish(ctx, requested, nil); err == nil {
		t.Fatal("anonymous publish succeeded")
	}

	if _, err := watcher.Publish(ctx, completed, nil); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("publish outside grant: %v", err)
	}

	if _, err := observer.Subscribe(ctx, "worker", requested); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("subscribe outside grant: %v", err)
	}

	subscription := wire.Subscription{Name: "worker", Subject: requested}
	if _, err := dreamer.Subscribe(ctx, subscription.Name, subscription.Subject); err != nil {
		t.Fatal(err)
	}

	if _, err := watcher.Publish(ctx, requested, nil); err != nil {
		t.Fatal(err)
	}

	store, err := srv.events.OpenStore(ctx)
	if err != nil {
		t.Fatal(err)
	}

	lease, _, err := store.Claim(ctx, "scoped:dreamer", subscription)
	if err != nil || lease == nil {
		t.Fatalf("claim delivery: %v", err)
	}

	if work, _, err := store.Claim(ctx, "scoped:dreamer", subscription); err != nil || work != nil {
		t.Fatalf("second concurrent claim: work=%v err=%v", work, err)
	}

	finish := wire.FinishRequest{Subscription: subscription, Lease: lease.Lease, Outcome: wire.Ack}
	if err := store.Finish(ctx, "scoped:observer", finish); !errors.Is(err, events.ErrSubscriptionMissing) {
		t.Fatalf("another client finished the lease: %v", err)
	}

	finish.Outcome = wire.Release
	if err := store.Finish(ctx, "scoped:dreamer", finish); err != nil {
		t.Fatal(err)
	}

	reclaimed, _, err := store.Claim(ctx, "scoped:dreamer", subscription)
	if err != nil || reclaimed == nil || reclaimed.Event.ID != lease.Event.ID || reclaimed.Lease == lease.Lease {
		t.Fatalf("claim after release: work=%v err=%v", reclaimed, err)
	}

	finish.Outcome = wire.Ack
	if err := store.Finish(ctx, "scoped:dreamer", finish); !errors.Is(err, events.ErrLeaseLost) {
		t.Fatalf("old lease acknowledged a new attempt: %v", err)
	}

	srv.RevokeClient("watcher")

	if _, err := watcher.Publish(ctx, requested, nil); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("revoked publish: %v", err)
	}
}

func TestNodeEventHandlerFailureRetriesWithoutBlockingNewWork(t *testing.T) {
	srv := eventTestServer(t, filepath.Join(t.TempDir(), "events.sqlite"))
	runEventServer(t, srv)

	watcher := eventTestNode(t, srv, watcherToken)
	dreamer := eventTestNode(t, srv, dreamerToken)

	sub, err := dreamer.Subscribe(t.Context(), "worker", requested)
	if err != nil {
		t.Fatal(err)
	}

	runEventSubscription(t, sub, func(_ context.Context, event node.Event) error {
		if string(event.Payload) == "false" {
			return errors.New("handler failed")
		}

		return nil
	})

	for _, payload := range []bool{false, true} {
		if _, err := watcher.Publish(t.Context(), requested, payload); err != nil {
			t.Fatal(err)
		}
	}

	history := waitForEventHistory(t, srv, func(history []events.Record) bool {
		return len(history) == 2 && history[0].Deliveries[0].State == "acknowledged" &&
			history[1].Deliveries[0].State == "failed"
	})
	if history[0].Deliveries[0].Attempts != 1 || history[1].Deliveries[0].Attempts != 3 {
		t.Fatalf("unexpected attempt counts: %+v", history)
	}
}

func eventTestServer(t *testing.T, path string) *Server {
	t.Helper()

	srv := New()
	if err := srv.SetEventStorePath(path); err != nil {
		t.Fatal(err)
	}

	clients := map[string]Client{
		"watcher":  {Token: watcherToken, Events: EventGrants{Publish: []string{requested}}},
		"dreamer":  {Token: dreamerToken, Events: EventGrants{Subscribe: []string{requested}, Publish: []string{completed}}},
		"observer": {Token: observerToken, Events: EventGrants{Subscribe: []string{completed}}},
	}

	for name, client := range clients {
		if err := srv.AddClient(name, client); err != nil {
			t.Fatal(err)
		}
	}

	return srv
}

func eventTestNode(t *testing.T, srv *Server, token string) *node.Node {
	t.Helper()

	n, err := node.New(node.Config{Name: "descriptive-only", ServerURL: "http://" + srv.Addr(), ClientToken: token})
	if err != nil {
		t.Fatal(err)
	}

	return n
}

func runEventServer(t *testing.T, srv *Server) func() {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)

	go func() { done <- srv.Run(ctx) }()

	stopped := false
	stop := func() {
		if stopped {
			return
		}

		stopped = true

		cancel()

		select {
		case err := <-done:
			if err != nil {
				t.Errorf("stop event server: %v", err)
			}
		case <-time.After(7 * time.Second):
			t.Error("event server did not stop")
		}
	}
	t.Cleanup(stop)

	select {
	case <-srv.Ready():
	case err := <-done:
		stopped = true

		cancel()
		t.Fatalf("start event server: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("event server did not start")
	}

	return stop
}

func runEventSubscription(t *testing.T, sub *node.Subscription, handler node.EventHandler) {
	t.Helper()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)

	go func() { done <- sub.Run(ctx, handler) }()

	t.Cleanup(func() {
		cancel()

		select {
		case err := <-done:
			if err != nil {
				t.Errorf("stop subscription: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("event subscription did not stop")
		}
	})
}

func eventHistory(t *testing.T, srv *Server) []events.Record {
	t.Helper()

	store, err := srv.events.OpenStore(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	history, err := store.History(t.Context(), 10)
	if err != nil {
		t.Fatal(err)
	}

	return history
}

func waitForEventHistory(t *testing.T, srv *Server, ready func([]events.Record) bool) []events.Record {
	t.Helper()

	deadline := time.NewTimer(8 * time.Second)
	defer deadline.Stop()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		history := eventHistory(t, srv)
		if ready(history) {
			return history
		}

		select {
		case <-ticker.C:
		case <-deadline.C:
			t.Fatalf("timed out waiting for event history: %+v", history)
		}
	}
}
