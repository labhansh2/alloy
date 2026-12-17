package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"time"

	"alloy/internal/events"

	"alloy/internal/wire"
)

// SetEventLogger opts into logging accepted event IDs and subjects for exact
// subjects. Payloads are never logged. Logging is best-effort after durable
// acceptance. Call before Run; the caller owns the logger and its destination.
func (s *Server) SetEventLogger(logger *slog.Logger, subjects ...string) error {
	if logger == nil || len(subjects) == 0 {
		return errors.New("an event logger and at least one subject are required")
	}

	grants, err := eventGrants(subjects)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started || s.loggingIn {
		return errors.New("event logger must be configured before Run and outside login")
	}

	s.eventLogger = logger
	s.eventLogSubjects = grants

	return nil
}

// SetEventStorePath selects a local SQLite file for this server before Run.
// By default, Alloy uses alloy/events/events.sqlite in the OS user config
// directory. Use a different path for independent Alloy instances.
func (s *Server) SetEventStorePath(path string) error {
	if path == "" {
		return errors.New("an event store path is required")
	}

	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started {
		return errors.New("event store path cannot change after Run begins")
	}

	s.eventPath = path

	return nil
}

func (s *Server) eventClient(w http.ResponseWriter, r *http.Request) (clientBinding, bool) {
	if r.Header.Get("Origin") != "" {
		http.Error(w, "browser event access is not supported", http.StatusForbidden)
		return clientBinding{}, false
	}

	s.mu.Lock()
	client, ok := s.clientLocked(r)
	s.mu.Unlock()

	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}

	return client, ok
}

func (s *Server) publishEvent(w http.ResponseWriter, r *http.Request) {
	client, ok := s.eventClient(w, r)
	if !ok {
		return
	}

	var request wire.PublishRequest
	if !readEventRequest(w, r, &request, wire.MaxPayload+1024) {
		return
	}

	if !wire.ValidEventName(request.Subject) || !json.Valid(request.Payload) || len(request.Payload) > wire.MaxPayload ||
		(request.CausationID != "" && (!wire.ValidEventName(request.CausationID) || !wire.ValidEventName(request.CorrelationID))) ||
		(request.CausationID == "" && request.CorrelationID != "") {
		http.Error(w, "invalid event subject, payload, or lineage", http.StatusBadRequest)
		return
	}

	if !client.local && !client.publishEvents[request.Subject] {
		http.Error(w, "event publish denied", http.StatusForbidden)
		return
	}

	id := rand.Text()

	correlation := request.CorrelationID
	if correlation == "" {
		correlation = id
	}

	event := wire.Event{
		ID: id, Subject: request.Subject, Producer: client.name,
		CorrelationID: correlation, CausationID: request.CausationID,
		PublishedAt: time.Now().UTC(), Payload: request.Payload,
	}

	store, err := s.events.OpenStore(r.Context())
	if err == nil {
		err = store.Publish(r.Context(), event)
	}

	if err != nil {
		writeEventError(w, err)
		return
	}

	if s.eventLogSubjects[event.Subject] {
		s.eventLogger.InfoContext(r.Context(), "accepted event", "route", wire.PublishPath,
			"event_id", event.ID, "subject", event.Subject)
	}

	s.events.Notify()
	writeEventJSON(w, http.StatusCreated, wire.Published{ID: id})
}

func (s *Server) subscribeEvent(w http.ResponseWriter, r *http.Request) {
	client, ok := s.eventClient(w, r)
	if !ok {
		return
	}

	var sub wire.Subscription
	if !readEventRequest(w, r, &sub, 1024) || !allowSubscription(w, client, sub) {
		return
	}

	store, err := s.events.OpenStore(r.Context())
	if err == nil {
		err = store.Subscribe(r.Context(), client.name, sub)
	}

	if err != nil {
		writeEventError(w, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) claimEvent(w http.ResponseWriter, r *http.Request) {
	client, ok := s.eventClient(w, r)
	if !ok {
		return
	}

	var sub wire.Subscription
	if !readEventRequest(w, r, &sub, 1024) || !allowSubscription(w, client, sub) {
		return
	}

	ctx := r.Context()

	store, err := s.events.OpenStore(ctx)
	if err != nil {
		writeEventError(w, err)
		return
	}

	deadline := time.Now().Add(wire.PollDuration)
	if !client.expiresAt.IsZero() && client.expiresAt.Before(deadline) {
		deadline = client.expiresAt
	}

	for ctx.Err() == nil {
		// Take the notification channel before checking the queue so a
		// concurrent publish cannot be missed between checking and waiting.
		changed := s.events.Changes()

		work, next, err := store.Claim(ctx, client.name, sub)
		if err != nil {
			if ctx.Err() == nil {
				writeEventError(w, err)
			}

			return
		}

		if work != nil {
			writeEventJSON(w, http.StatusOK, work)
			return
		}

		if !time.Now().Before(deadline) {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if next.IsZero() || next.After(deadline) {
			next = deadline
		}

		waitForEvent(ctx, changed, next)

		// A wait is not an admission to a future delivery.
		if ctx.Err() == nil {
			if _, ok := s.eventClient(w, r); !ok {
				return
			}
		}
	}
}

func waitForEvent(ctx context.Context, changed <-chan struct{}, deadline time.Time) {
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()

	select {
	case <-ctx.Done():
	case <-changed:
	case <-timer.C:
	}
}

func (s *Server) finishEvent(w http.ResponseWriter, r *http.Request) {
	client, ok := s.eventClient(w, r)
	if !ok {
		return
	}

	var request wire.FinishRequest
	if !readEventRequest(w, r, &request, 1024) || !allowSubscription(w, client, request.Subscription) {
		return
	}

	if !wire.ValidEventName(request.Lease) || (request.Outcome != wire.Ack && request.Outcome != wire.Fail && request.Outcome != wire.Release) {
		http.Error(w, "invalid delivery outcome", http.StatusBadRequest)
		return
	}

	store, err := s.events.OpenStore(r.Context())
	if err == nil {
		err = store.Finish(r.Context(), client.name, request)
	}

	if err != nil {
		writeEventError(w, err)
		return
	}

	s.events.Notify()
	w.WriteHeader(http.StatusNoContent)
}

func allowSubscription(w http.ResponseWriter, client clientBinding, sub wire.Subscription) bool {
	if !wire.ValidEventName(sub.Name) || !wire.ValidEventName(sub.Subject) {
		http.Error(w, "invalid event subscription name or subject", http.StatusBadRequest)
		return false
	}

	if !client.local && !client.subscribeEvents[sub.Subject] {
		http.Error(w, "event subscription denied", http.StatusForbidden)
		return false
	}

	return true
}

func readEventRequest(w http.ResponseWriter, r *http.Request, target any, limit int64) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()

	err := decoder.Decode(target)
	if err == nil {
		var extra json.RawMessage

		err = decoder.Decode(&extra)
		if errors.Is(err, io.EOF) {
			return true
		}
	}

	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		http.Error(w, "event request too large", http.StatusRequestEntityTooLarge)
		return false
	}

	http.Error(w, "invalid event request", http.StatusBadRequest)

	return false
}

func writeEventError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, events.ErrSubjectConflict), errors.Is(err, events.ErrLeaseLost):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, events.ErrSubscriptionMissing):
		http.Error(w, err.Error(), http.StatusNotFound)
	default:
		http.Error(w, "event storage unavailable", http.StatusServiceUnavailable)
	}
}

func writeEventJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
}

func eventGrants(subjects []string) (map[string]bool, error) {
	grants := make(map[string]bool, len(subjects))
	for _, subject := range subjects {
		if !wire.ValidEventName(subject) {
			return nil, errors.New("invalid event subject grant")
		}

		grants[subject] = true
	}

	return grants, nil
}
