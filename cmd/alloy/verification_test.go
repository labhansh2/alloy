package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	upstreamhttp "alloy/internal/http"
	"alloy/internal/serverdefinition"
	"alloy/service"
)

func TestManagementTimeoutIsScopedToVerification(t *testing.T) {
	if managementTimeout(http.MethodPost, verifyManagementPath) <= upstreamhttp.VerificationTimeout {
		t.Fatal("management deadline does not cover the probe and result delivery")
	}

	for _, path := range []string{"/status", "/auth/status", "/auth/setup", "/auth/logout"} {
		if managementTimeout(http.MethodPost, path) != time.Second {
			t.Fatal("verification changed an ordinary management deadline", path)
		}
	}

	if managementTimeout(http.MethodGet, verifyManagementPath) != time.Second {
		t.Fatal("verification deadline applied to another method")
	}
}

func TestLiveVerificationOutlastsOrdinaryManagementDeadlines(t *testing.T) {
	root := testHome(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		timer := time.NewTimer(6 * time.Second)
		defer timer.Stop()

		select {
		case <-timer.C:
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(upstream.Close)

	inProcessDaemon(t, root, serverdefinition.Definition{
		SchemaVersion: 1, Name: "verify", Access: serverdefinition.Access{Mode: "same_user"},
		Resources: map[string]serverdefinition.Resource{
			"public": {Kind: "http", Endpoint: upstream.URL, Auth: &serverdefinition.Auth{Mode: "none"}, Verify: &service.Verification{Path: "check"}},
		},
	})

	var result service.VerificationResult
	if err := json.Unmarshal([]byte(command(t, "verify", "public", "--server", "verify", "--json")), &result); err != nil || result.State != "verified" {
		t.Fatal(result, err)
	}
}

func TestLiveVerificationHonorsCallerCancellation(t *testing.T) {
	root := testHome(t)
	entered, canceled := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(canceled)
	}))
	t.Cleanup(upstream.Close)

	cfg := inProcessDaemon(t, root, serverdefinition.Definition{
		SchemaVersion: 1, Name: "verify", Access: serverdefinition.Access{Mode: "same_user"},
		Resources: map[string]serverdefinition.Resource{
			"public": {Kind: "http", Endpoint: upstream.URL, Auth: &serverdefinition.Auth{Mode: "none"}, Verify: &service.Verification{Path: "check"}},
		},
	})

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	done := make(chan error, 1)

	go func() {
		var result service.VerificationResult
		done <- controlValue(ctx, root, cfg.Name, "POST", "/auth/verify", setupSelection{Selection: "http/public", Revision: definitionRevision(cfg.Definition)}, &result)
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("verification did not reach upstream")
	}

	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("caller cancellation was hidden", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("verification ignored caller cancellation")
	}

	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation did not reach upstream")
	}
}
