package http

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// VerificationTimeout bounds the complete probe, including authentication and
// the bounded response read. Management callers must allow time to return it.
const VerificationTimeout = 10 * time.Second

type Verification struct {
	Method string `json:"method,omitempty"`
	Path   string `json:"path"`
}

func CompileVerification(config *Verification) (*Verification, error) {
	if config == nil {
		return nil, nil
	}

	next := *config
	if next.Method == "" {
		next.Method = http.MethodGet
	}

	u, err := url.Parse(next.Path)
	if err != nil || next.Path == "" || strings.HasPrefix(next.Path, "/") || strings.ContainsAny(next.Path, "?#%\\") || u.IsAbs() || u.Host != "" || !SafePath(next.Path) || (next.Method != http.MethodGet && next.Method != http.MethodHead) {
		return nil, errors.New("verification requires GET/HEAD and a safe relative path")
	}

	return &next, nil
}

// Probe uses the same policy and credential application as an ordinary request,
// but never follows redirects or forwards response bodies into diagnostics.
func Probe(ctx context.Context, endpoint string, config Verification, policy RequestPolicy, authenticate func(*http.Request) error) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, VerificationTimeout)
	defer cancel()

	u, err := URL(endpoint)
	if err != nil {
		return 0, ErrUnavailable
	}

	target := *u
	target.Path = strings.TrimSuffix(u.Path, "/") + "/" + config.Path

	r, err := http.NewRequestWithContext(ctx, config.Method, target.String(), nil)
	if err != nil {
		return 0, ErrUnavailable
	}

	if err := policy.Apply(r); err != nil {
		return 0, ErrUnavailable
	}

	before := *r.URL
	if err := authenticate(r); err != nil {
		return 0, err
	}

	if r.URL == nil || r.URL.String() != before.String() || (r.Host != "" && r.Host != before.Host) {
		return 0, ErrUnavailable
	}

	client := &http.Client{Transport: Origins(nativeTransport, Origin(u)), CheckRedirect: RejectRedirect}

	response, err := client.Do(r)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}

		return 0, ErrUnavailable
	}
	defer response.Body.Close()

	n, err := io.Copy(io.Discard, io.LimitReader(response.Body, (64<<10)+1))
	if err != nil || n > 64<<10 {
		return 0, ErrUnavailable
	}

	return response.StatusCode, nil
}
