package sdkprotocol_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"time"

	"alloy/harness"
	"alloy/internal/wire"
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
	sub := wire.Subscription{Name: "inbox", Subject: "input.v1"}
	actual := map[string]any{
		"version": 1,
		"routes": map[string]any{
			"httpPrefix":           wire.HTTPPrefix,
			"providerPrefix":       wire.ProviderPrefix,
			"mcpPrefix":            wire.MCPPrefix,
			"publicEndpointHeader": wire.MCPEndpointHeader,
			"profilePrefix":        wire.HarnessProfilePrefix,
			"publishPath":          wire.PublishPath,
			"subscribePath":        wire.SubscribePath,
			"claimPath":            wire.ClaimPath,
			"finishPath":           wire.FinishPath,
		},
		"limits": map[string]any{
			"maxPayloadBytes":   wire.MaxPayload,
			"maxProfileBytes":   wire.MaxProfileBytes,
			"pollMilliseconds":  wire.PollDuration.Milliseconds(),
			"leaseMilliseconds": wire.LeaseDuration.Milliseconds(),
		},
		"examples": map[string]any{
			"http": map[string]string{
				"name": "records.v1", "accessPath": wire.HTTPAccessPath("records.v1"),
				"basePath": wire.HTTPGatewayPath("records.v1") + "/",
			},
			"encodedPayload": string(encodedPayload),
			"publish":        wire.PublishRequest{Subject: sub.Subject, Payload: payload, CorrelationID: "root-event", CausationID: "previous-event"},
			"published":      wire.Published{ID: "accepted-event"},
			"subscription":   sub,
			"leasedEvent": wire.LeasedEvent{Event: wire.Event{
				ID: "accepted-event", Subject: sub.Subject, Producer: "sender",
				CorrelationID: "root-event", CausationID: "previous-event", PublishedAt: publishedAt, Payload: payload,
			}, Lease: "lease-id", ExpiresAt: publishedAt.Add(wire.LeaseDuration)},
			"finish": wire.FinishRequest{Subscription: sub, Lease: "lease-id", Outcome: wire.Ack},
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
