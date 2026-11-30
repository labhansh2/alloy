package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"alloy/provider"
	"alloy/provider/openai"
)

func TestIncompleteStreamsNeverExecuteWorkflow(t *testing.T) {
	for _, event := range []string{"response.created", "response.failed", "response.incomplete", "error"} {
		t.Run(event, func(t *testing.T) {
			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprintf(w, "event: %s\ndata: {\"type\":%q}\n\n", event, event)
			}))
			defer remote.Close()

			client := openai.Client(provider.NewConnection(remote.URL+"/", "test-token"))
			if result, err := completeResponse(context.Background(), client, nil, nil); err == nil || result != nil {
				t.Fatal("unsuccessful stream was admitted as a completed tool response")
			}
		})
	}
}
