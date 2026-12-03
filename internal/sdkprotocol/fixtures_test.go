package sdkprotocol_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"

	"alloy/harness"
	events "alloy/internal/events/wire"
	profiles "alloy/internal/harness/wire"
	mcp "alloy/internal/mcp/wire"
	provider "alloy/internal/provider/wire"
)

// A change here requires an explicit compatibility review of both SDKs. This
// snapshot does not add version negotiation or promise indefinite wire stability.
func TestSharedSDKProtocolFixture(t *testing.T) {
	payload := json.RawMessage(`{"text":"hello","count":2}`)

	encodedPayload, err := json.Marshal("<>&\u2028\u2029")
	if err != nil {
		t.Fatal(err)
	}

	publishedAt := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	sub := events.Subscription{Name: "inbox", Subject: "input.v1"}
	actual := map[string]any{
		"version": 1,
		"routes": map[string]any{
			"providerPrefix":       provider.Prefix,
			"mcpPrefix":            mcp.Prefix,
			"publicEndpointHeader": mcp.EndpointHeader,
			"profilePrefix":        profiles.Prefix,
			"publishPath":          events.PublishPath,
			"subscribePath":        events.SubscribePath,
			"claimPath":            events.ClaimPath,
			"finishPath":           events.FinishPath,
		},
		"limits": map[string]any{
			"maxPayloadBytes":   events.MaxPayload,
			"maxProfileBytes":   profiles.MaxProfileBytes,
			"pollMilliseconds":  events.PollDuration.Milliseconds(),
			"leaseMilliseconds": events.LeaseDuration.Milliseconds(),
		},
		"examples": map[string]any{
			"encodedPayload": string(encodedPayload),
			"publish":        events.PublishRequest{Subject: sub.Subject, Payload: payload, CorrelationID: "root-event", CausationID: "previous-event"},
			"published":      events.Published{ID: "accepted-event"},
			"subscription":   sub,
			"leasedEvent": events.LeasedEvent{Event: events.Event{
				ID: "accepted-event", Subject: sub.Subject, Producer: "sender",
				CorrelationID: "root-event", CausationID: "previous-event", PublishedAt: publishedAt, Payload: payload,
			}, Lease: "lease-id", ExpiresAt: publishedAt.Add(events.LeaseDuration)},
			"finish": events.FinishRequest{Subscription: sub, Lease: "lease-id", Outcome: events.Ack},
			"profile": harness.Profile{Provider: "fixture", MCP: []string{"notes"}, Codex: &harness.CodexOptions{
				Model: "fixture-model", SandboxMode: "read-only", DisableShell: true,
			}},
		},
	}

	b, err := os.ReadFile("../../sdk/protocol/v1.json")
	if err != nil {
		t.Fatal(err)
	}

	var want, got any
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}

	b, err = json.Marshal(actual)
	if err != nil {
		t.Fatal(err)
	}

	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(want, got) {
		t.Fatal("Go SDK protocol differs from sdk/protocol/v1.json; review both SDKs before updating the snapshot")
	}
}
