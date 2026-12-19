package openai_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"alloy/node"
	"alloy/provider"
	"alloy/provider/openai"
	"alloy/server"
	"alloy/service"

	native "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
)

func TestClientUsesNativeResponses(t *testing.T) {
	upstreamCanceled := make(chan struct{})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer upstream-secret" {
			t.Error("client did not use the native route and server-side auth")
		}

		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"model":"test-model"`) {
			t.Error("client did not send the selected model")
		}

		if !strings.Contains(string(body), `"store":false`) || !strings.Contains(string(body), `"stream":true`) || strings.Contains(string(body), "max_output_tokens") {
			t.Error("request does not meet the ChatGPT plan Responses contract")
		}

		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_test\",\"status\":\"completed\"}}\n\n")
		_ = http.NewResponseController(w).Flush()

		<-r.Context().Done()
		close(upstreamCanceled)
	}))
	defer upstream.Close()

	srv := server.New()

	t.Setenv("TEST_OPENAI_UPSTREAM_KEY", "upstream-secret")

	auth := service.APIKey{Header: "Authorization", Source: service.Environment("TEST_OPENAI_UPSTREAM_KEY")}
	if err := srv.AddProvider("test", provider.Config{HTTP: service.HTTP{BaseURL: upstream.URL + "/v1", Auth: auth}}); err != nil {
		t.Fatal(err)
	}

	token := strings.Repeat("a", 32)
	if err := srv.AddClient("example", server.Client{Token: token, Providers: []string{"test"}}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	done := make(chan error, 1)

	go func() {
		done <- srv.Run(ctx)
	}()

	defer func() {
		cancel()

		if err := <-done; err != nil {
			t.Error(err)
		}
	}()

	select {
	case <-srv.Ready():
	case <-ctx.Done():
		t.Fatal("server did not become ready")
	}

	n, err := node.New(node.Config{Name: "example", ServerURL: "http://" + srv.Addr(), ClientToken: token})
	if err != nil {
		t.Fatal(err)
	}

	connection, err := n.Provider(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}

	client := openai.Client(connection)

	streamCtx, stopStream := context.WithCancel(t.Context())
	defer stopStream()

	stream := client.Responses.NewStreaming(streamCtx, responses.ResponseNewParams{
		Model: "test-model",
		Input: responses.ResponseNewParamsInputUnion{OfInputItemList: responses.ResponseInputParam{
			responses.ResponseInputItemParamOfMessage("hello", responses.EasyInputMessageRoleUser),
		}},
		Store: native.Bool(false),
	})
	defer stream.Close()

	if !stream.Next() || stream.Current().Type != "response.completed" {
		t.Fatalf("native SDK did not receive response.completed: %v", stream.Err())
	}

	stopStream()

	if stream.Next() || !errors.Is(stream.Err(), context.Canceled) {
		t.Fatalf("native stream did not report caller cancellation: %v", stream.Err())
	}

	select {
	case <-upstreamCanceled:
	case <-ctx.Done():
		t.Fatal("upstream did not observe stream cancellation")
	}
}

func TestNativeClientUsesAlloyAuth(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" || !slices.Equal(r.Header.Values("Authorization"), []string{"Bearer alloy-token"}) {
			t.Error("native client connection settings were not applied")
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[],"object":"list"}`)
	}))
	defer upstream.Close()

	client := openai.Client(provider.NewConnection(upstream.URL+"/", "alloy-token"))
	if _, err := client.Models.List(context.Background()); err != nil {
		t.Fatal(err)
	}
}
