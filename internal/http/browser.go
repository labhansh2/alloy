package http

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

// Authorize serves one state-bound callback on an already bound loopback
// listener. announce runs after serving starts and must honor ctx. validate adds
// integration-specific issuer/client checks. Neither callback may retain secrets
// in errors. All server goroutines are stopped before returning.
func Authorize(ctx context.Context, listener net.Listener, path, state string, announce func(context.Context), validate func(url.Values) error) (url.Values, error) {
	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok || !address.IP.IsLoopback() || state == "" || path == "" || path[0] != '/' {
		return nil, errors.New("OAuth callback requires loopback, path, and state")
	}

	type result struct {
		values url.Values
		err    error
	}

	results := make(chan result, 1)

	var mu sync.Mutex

	consumed := false
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'")

		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || r.Method != http.MethodGet || r.URL.Path != path || r.Host != listener.Addr().String() || len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			http.Error(w, "invalid login callback", http.StatusBadRequest)
			return
		}

		mu.Lock()
		defer mu.Unlock()

		if consumed {
			http.Error(w, "login callback already used", http.StatusBadRequest)
			return
		}

		consumed = true

		if len(q["error"]) != 0 || len(q["code"]) != 1 || q.Get("code") == "" {
			err = errors.New("OAuth authorization declined or invalid")
		} else if validate != nil {
			err = validate(q)
		}

		if err != nil {
			results <- result{err: err}

			http.Error(w, "authorization failed", http.StatusBadRequest)

			return
		}

		results <- result{values: q}

		_, _ = io.WriteString(w, "Authorization received. Return to the terminal to finish verification.")
	})
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, MaxHeaderBytes: 16 << 10}
	done := make(chan struct{})

	go func() { defer close(done); _ = server.Serve(listener) }()

	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		_ = server.Shutdown(shutdown)
		_ = server.Close()

		<-done
	}()

	if announce != nil {
		announce(ctx)
	}

	select {
	case value := <-results:
		return value.values, value.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-done:
		return nil, errors.New("OAuth callback server stopped")
	}
}

func OpenBrowser(ctx context.Context, link string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	var command *exec.Cmd

	switch runtime.GOOS {
	case "darwin":
		command = exec.CommandContext(ctx, "open", link)
	case "windows":
		command = exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", link)
	default:
		command = exec.CommandContext(ctx, "xdg-open", link)
	}

	return command.Run()
}
