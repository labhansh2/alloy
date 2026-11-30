package auth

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
	"strconv"
	"sync"
	"time"
)

func validRedirect(value string) bool {
	u, err := url.Parse(value)
	if err != nil {
		return false
	}

	port, err := strconv.Atoi(u.Port())

	return err == nil && port > 0 && port <= 65535 && u.Scheme == "http" && u.Host == "127.0.0.1:"+strconv.Itoa(port) &&
		u.EscapedPath() == "/oauth/callback" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

type callbackResult struct {
	code string
	err  error
}

func (m *Manager) authorize(ctx context.Context, listener net.Listener, state, link, issuer string, requireIssuer bool) (string, error) {
	result := make(chan callbackResult, 1)

	var mu sync.Mutex

	consumed := false
	mux := http.NewServeMux()
	mux.HandleFunc("GET /oauth/callback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'")

		q := r.URL.Query()
		if r.Host != listener.Addr().String() || len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			http.Error(w, "invalid login state or host", http.StatusBadRequest)
			return
		}

		mu.Lock()
		defer mu.Unlock()

		if consumed {
			http.Error(w, "login callback already used", http.StatusBadRequest)
			return
		}

		consumed = true

		if q.Get("error") != "" || len(q["code"]) != 1 || q.Get("code") == "" || len(q["iss"]) > 1 ||
			(requireIssuer && q.Get("iss") != issuer) || (q.Get("iss") != "" && q.Get("iss") != issuer) {
			result <- callbackResult{err: errors.New("MCP OAuth browser authorization failed or returned an unexpected issuer")}

			http.Error(w, "authorization failed", http.StatusBadRequest)

			return
		}

		result <- callbackResult{code: q.Get("code")}

		_, _ = io.WriteString(w, "Authorization received. Return to the terminal to finish verification.")
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, MaxHeaderBytes: 16 << 10}
	done := make(chan struct{})

	go func() { defer close(done); _ = server.Serve(listener) }()

	defer func() { _ = server.Close(); <-done }()

	m.output("MCP OAuth: authorize access in your browser. If it does not open, visit:\n" + link)

	browserCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	if err := m.browser(browserCtx, link); err != nil {
		m.output("Could not open the browser. Open the printed URL on this machine; the callback is local.")
	}

	cancel()

	select {
	case value := <-result:
		return value.code, value.err
	case <-ctx.Done():
		return "", ctx.Err()
	case <-done:
		return "", errors.New("MCP OAuth login callback server stopped")
	}
}

func openBrowser(ctx context.Context, link string) error {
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
