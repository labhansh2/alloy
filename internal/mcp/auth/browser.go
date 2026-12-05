package auth

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strconv"
	"time"

	upstream "alloy/internal/http"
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

func (m *Manager) authorize(ctx context.Context, listener net.Listener, state, link, issuer string, requireIssuer bool) (string, error) {
	values, err := upstream.Authorize(ctx, listener, "/oauth/callback", state, func(ctx context.Context) {
		m.output("MCP OAuth: authorize access in your browser. If it does not open, visit:\n" + link)

		browserCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()

		if err := m.browser(browserCtx, link); err != nil {
			m.output("Could not open the browser. Open the printed URL on this machine; the callback is local.")
		}
	}, func(q url.Values) error {
		if len(q["iss"]) > 1 || (requireIssuer && q.Get("iss") != issuer) || (q.Get("iss") != "" && q.Get("iss") != issuer) {
			return errors.New("MCP OAuth browser authorization returned an unexpected issuer")
		}

		return nil
	})

	return values.Get("code"), err
}

var openBrowser = upstream.OpenBrowser
