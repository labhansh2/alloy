package node

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	upstream "alloy/internal/http"
)

// accessTimeout bounds one authenticated access check, including any small
// response read. Native gateway traffic uses its own per-request deadlines.
const accessTimeout = 5 * time.Second

// AccessError reports that the Alloy server rejected an authenticated access
// check. Match it with errors.As to inspect the HTTP status. It carries no
// response body, token, or server detail; the calling method identifies the
// resource.
type AccessError struct {
	// StatusCode is the HTTP status returned by the server for the rejected
	// access check.
	StatusCode int

	resource string
}

func (e *AccessError) Error() string {
	return fmt.Sprintf("%s access rejected (HTTP %d)", e.resource, e.StatusCode)
}

// accessRequest describes one authenticated access check. resource labels the
// capability in diagnostics and is never sent to the server.
type accessRequest struct {
	resource string
	path     string
	query    url.Values
	success  int
}

// access performs one authenticated access check with rejected redirects and
// ambient proxies disabled. It returns the response only when its status equals
// the request's expected success status; the caller owns closing the body.
// Caller cancellation and deadlines are preserved for errors.Is.
func (n *Node) access(ctx context.Context, request accessRequest) (*http.Response, error) {
	if n.token == "" {
		return nil, fmt.Errorf("%s access requires an Alloy client token", request.resource)
	}

	r, err := http.NewRequestWithContext(ctx, http.MethodGet, n.serverURL+request.path, nil)
	if err != nil {
		return nil, fmt.Errorf("create %s access request", request.resource)
	}

	r.Header.Set("Authorization", "Bearer "+n.token)

	if len(request.query) > 0 {
		r.URL.RawQuery = request.query.Encode()
	}

	client := upstream.Client(accessTimeout)
	// Return redirect responses without following them so every unexpected
	// status, including 3xx, is rejected without contacting another destination.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	response, err := client.Do(r)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, fmt.Errorf("%s access request failed: %w", request.resource, ctxErr)
		}

		return nil, fmt.Errorf("%s access request failed", request.resource)
	}

	if response.StatusCode != request.success {
		_ = response.Body.Close()
		return nil, &AccessError{StatusCode: response.StatusCode, resource: request.resource}
	}

	return response, nil
}
