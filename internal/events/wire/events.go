// Package wire defines the private HTTP protocol for node event delivery.
package wire

import (
	"encoding/json"
	"regexp"
	"time"
)

const (
	PublishPath   = "/v1/events"
	SubscribePath = "/v1/events/subscriptions"
	ClaimPath     = SubscribePath + "/claim"
	FinishPath    = SubscribePath + "/finish"

	MaxPayload    = 512 << 10
	LeaseDuration = 5 * time.Minute
	PollDuration  = 10 * time.Second
)

type Event struct {
	ID            string          `json:"id"`
	Subject       string          `json:"subject"`
	Producer      string          `json:"producer"`
	CorrelationID string          `json:"correlationId"`
	CausationID   string          `json:"causationId,omitempty"`
	PublishedAt   time.Time       `json:"publishedAt"`
	Payload       json.RawMessage `json:"payload"`
}

type PublishRequest struct {
	Subject       string          `json:"subject"`
	Payload       json.RawMessage `json:"payload"`
	CorrelationID string          `json:"correlationId,omitempty"`
	CausationID   string          `json:"causationId,omitempty"`
}

type Published struct {
	ID string `json:"id"`
}

type Subscription struct {
	Name    string `json:"name"`
	Subject string `json:"subject"`
}

type LeasedEvent struct {
	Event     Event     `json:"event"`
	Lease     string    `json:"lease"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type Outcome string

const (
	Ack     Outcome = "ack"
	Fail    Outcome = "fail"
	Release Outcome = "release"
)

type FinishRequest struct {
	Subscription
	Lease   string  `json:"lease"`
	Outcome Outcome `json:"outcome"`
}

var exactName = regexp.MustCompile(`^[a-zA-Z0-9_-]+(\.[a-zA-Z0-9_-]+)*$`)

func ValidName(name string) bool {
	return len(name) <= 128 && exactName.MatchString(name)
}
