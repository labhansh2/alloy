package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"

	"alloy/internal/events/wire"
)

// Event is a message accepted by Alloy. ID stays stable across delivery
// attempts, and Producer is the server-authenticated client name.
type Event struct {
	ID            string
	Subject       string
	Producer      string
	CorrelationID string
	CausationID   string
	PublishedAt   time.Time
	Payload       json.RawMessage
}

// EventHandler runs in the subscribing application. Return nil to acknowledge
// an event or an error to retry it. Honor cancellation and use Event.ID to
// deduplicate side effects. Publish with the provided context to link results.
type EventHandler func(context.Context, Event) error

// Subscription is a durable subscription owned by the authenticated client.
// Run processes its deliveries until canceled. Do not copy a Subscription.
type Subscription struct {
	node     *Node
	contract wire.Subscription
	running  atomic.Bool
}

type eventOriginKey struct{}

type eventOrigin struct {
	node              *Node
	id, correlationID string
}

// Publish persists an event and its matching deliveries at Alloy. The returned
// ID confirms durable acceptance, even if nobody subscribed. Publish does not
// require Node.Run. The encoded JSON payload may be at most 512 KiB.
func (n *Node) Publish(ctx context.Context, subject string, payload any) (string, error) {
	if !wire.ValidName(subject) {
		return "", errors.New("invalid event subject")
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encode event payload: %w", err)
	}

	if len(body) > wire.MaxPayload {
		return "", errors.New("event payload exceeds 512 KiB")
	}

	request := wire.PublishRequest{Subject: subject, Payload: body}
	if origin, ok := ctx.Value(eventOriginKey{}).(eventOrigin); ok && origin.node == n {
		request.CausationID = origin.id
		request.CorrelationID = origin.correlationID
	}

	var result wire.Published

	_, err = n.eventRequest(ctx, wire.PublishPath, request, http.StatusCreated, &result)
	if err != nil {
		return "", err
	}

	if !wire.ValidName(result.ID) {
		return "", errors.New("invalid event receipt")
	}

	return result.ID, nil
}

// Subscribe creates or reopens a durable exact-subject subscription. The
// server starts holding newly published events as soon as this succeeds, even
// while the subscriber is offline. Names are scoped to the authenticated client and
// cannot be reused for a different subject. Node.Run is not required.
func (n *Node) Subscribe(ctx context.Context, name, subject string) (*Subscription, error) {
	if !wire.ValidName(name) || !wire.ValidName(subject) {
		return nil, errors.New("invalid event subscription name or subject")
	}

	contract := wire.Subscription{Name: name, Subject: subject}
	if _, err := n.eventRequest(ctx, wire.SubscribePath, contract, http.StatusNoContent, nil); err != nil {
		return nil, err
	}

	return &Subscription{node: n, contract: contract}, nil
}

// Run receives events and invokes handler serially. It returns nil on caller
// cancellation and returns transport/authentication errors to the application.
// A canceled or expired delivery can run again. The application owns Run's
// lifecycle; this method does not start a background process or Node.Run.
func (s *Subscription) Run(ctx context.Context, handler EventHandler) error {
	if handler == nil {
		return errors.New("an event handler is required")
	}

	if !s.running.CompareAndSwap(false, true) {
		return errors.New("event subscription is already running")
	}

	defer s.running.Store(false)

	for ctx.Err() == nil {
		var delivery wire.LeasedEvent

		status, err := s.node.eventRequest(ctx, wire.ClaimPath, s.contract, http.StatusOK, &delivery)
		if ctx.Err() != nil {
			return nil
		}

		if err != nil {
			return err
		}

		if status == http.StatusNoContent {
			continue
		}

		if !wire.ValidName(delivery.Lease) || delivery.Event.Subject != s.contract.Subject ||
			!wire.ValidName(delivery.Event.ID) || delivery.ExpiresAt.IsZero() {
			return errors.New("invalid event delivery")
		}

		if err := s.handle(ctx, handler, delivery); err != nil {
			return err
		}
	}

	return nil
}

func (s *Subscription) handle(ctx context.Context, handler EventHandler, delivery wire.LeasedEvent) error {
	event := Event(delivery.Event)
	origin := eventOrigin{node: s.node, id: event.ID, correlationID: event.CorrelationID}

	// Leave time to report the outcome before the lease expires.
	handlerCtx, cancel := context.WithDeadline(context.WithValue(ctx, eventOriginKey{}, origin), delivery.ExpiresAt.Add(-2*time.Second))

	outcome := wire.Release
	if handlerCtx.Err() == nil {
		outcome = wire.Fail
		if invokeEventHandler(handlerCtx, handler, event) && handlerCtx.Err() == nil {
			outcome = wire.Ack
		}
	}

	cancel()

	if ctx.Err() != nil {
		outcome = wire.Release
	}

	finish := wire.FinishRequest{Subscription: s.contract, Lease: delivery.Lease, Outcome: outcome}

	finishCtx, finishCancel := context.WithTimeout(context.WithoutCancel(ctx), min(3*time.Second, time.Until(delivery.ExpiresAt)))
	defer finishCancel()

	status, err := s.node.eventRequest(finishCtx, wire.FinishPath, finish, http.StatusNoContent, nil)
	if ctx.Err() != nil || !time.Now().Before(delivery.ExpiresAt) || status == http.StatusConflict {
		// The server can redeliver an unacknowledged lease.
		return nil
	}

	return err
}

func invokeEventHandler(ctx context.Context, handler EventHandler, event Event) (success bool) {
	defer func() {
		// Handler panics count as failures. Error or panic contents may carry
		// private payload data and are never sent to the broker.
		if recover() != nil {
			success = false
		}
	}()

	return handler(ctx, event) == nil
}

var eventClient = &http.Client{
	Transport: &http.Transport{
		IdleConnTimeout: 30 * time.Second,
		MaxIdleConns:    32,
	},
	Timeout: wire.PollDuration + 5*time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func (n *Node) eventRequest(ctx context.Context, path string, value any, want int, target any) (int, error) {
	if n.token == "" {
		return 0, errors.New("event access requires an Alloy client token")
	}

	body, err := json.Marshal(value)
	if err != nil {
		return 0, err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, n.serverURL+path, bytes.NewReader(body))
	if err != nil {
		return 0, errors.New("cannot create Alloy event request")
	}

	request.Header.Set("Authorization", "Bearer "+n.token)
	request.Header.Set("X-Alloy-Node", n.name)
	request.Header.Set("Content-Type", "application/json")

	response, err := eventClient.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}

		return 0, errors.New("Alloy event request failed")
	}
	defer response.Body.Close()

	if path == wire.ClaimPath && response.StatusCode == http.StatusNoContent {
		return response.StatusCode, nil
	}

	if response.StatusCode != want {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 1024))
		return response.StatusCode, fmt.Errorf("Alloy event request rejected (HTTP %d)", response.StatusCode)
	}

	if target != nil {
		decoder := json.NewDecoder(io.LimitReader(response.Body, wire.MaxPayload+2048))
		if err := decoder.Decode(target); err != nil {
			return response.StatusCode, errors.New("invalid Alloy event response")
		}
	}

	return response.StatusCode, nil
}
