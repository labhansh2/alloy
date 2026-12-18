package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

func runUpstream(ctx context.Context, address string) error {
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		return err
	}
	defer listener.Close()

	if !listener.Addr().(*net.TCPAddr).IP.IsLoopback() {
		return errors.New("the demo upstream must listen on loopback")
	}

	web := &http.Server{Handler: demoUpstream(), ReadHeaderTimeout: 5 * time.Second}

	stop := context.AfterFunc(ctx, func() { _ = web.Close() })
	defer stop()

	fmt.Printf("http://%s\n", listener.Addr())

	if err := web.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}

func demoUpstream() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /daily", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+demoKey {
			http.Error(w, "invalid upstream credential", http.StatusUnauthorized)

			return
		}

		_, _ = io.WriteString(w, "daily report")
	})
	mux.HandleFunc("POST /responses", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+demoKey {
			http.Error(w, "invalid upstream credential", http.StatusUnauthorized)

			return
		}

		var request struct{ Model, Input string }
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request); err != nil ||
			request.Model != "briefing-demo" || request.Input != "Summarize the morning report." {
			http.Error(w, "unexpected Responses request", http.StatusBadRequest)

			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"resp_demo","object":"response","status":"completed","output":[{"type":"message","id":"msg_demo","role":"assistant","status":"completed","content":[{"type":"output_text","text":"morning summary","annotations":[]}]}]}`)
	})

	upstream := native.NewServer(&native.Implementation{Name: "briefing-notes", Version: "1"}, nil)
	native.AddTool(upstream, &native.Tool{Name: "note", Description: "Return the latest briefing note."},
		func(context.Context, *native.CallToolRequest, struct{}) (*native.CallToolResult, any, error) {
			return &native.CallToolResult{Content: []native.Content{&native.TextContent{Text: "meeting at nine"}}}, nil, nil
		},
	)

	mux.Handle("/mcp", native.NewStreamableHTTPHandler(func(*http.Request) *native.Server { return upstream },
		&native.StreamableHTTPOptions{JSONResponse: true, SessionTimeout: time.Minute}))

	return mux
}
