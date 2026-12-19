package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	upstream "alloy/internal/http"
	"alloy/internal/http/gateway"
	"alloy/service"
)

type verificationKey struct{}

// httpConnection is shared by provider and general HTTP registrations. Cached
// evidence is per resource and per effective credential, never per shared profile.
type httpConnection struct {
	config   service.HTTP
	gateway  *gateway.Gateway
	runtime  *authRuntime
	mu       sync.Mutex
	evidence *service.VerificationResult
	digest   [32]byte
}

func (s *Server) registerHTTPLocked(resource string, config service.HTTP, authID string, runtime *authRuntime) error {
	policy, err := upstream.CompilePolicy(config.Request, runtime.header)
	if err != nil {
		return err
	}

	verify, err := upstream.CompileVerification(config.Verify)
	if err != nil {
		return err
	}

	config.Request, config.Verify = policy, verify

	c := &httpConnection{config: config, runtime: runtime}

	c.gateway, err = gateway.New(gateway.Config{
		BaseURL: config.BaseURL, Auth: c.authenticate,
		Request: config.Request, ObserveResponse: c.observe,
		Timeout: config.Timeout, MaxRequestBytes: config.MaxRequestBytes,
		MaxConcurrentRequests: config.MaxConcurrentRequests,
	})
	if err != nil {
		return err
	}

	s.commitAuthLocked(authID, resource, runtime)

	if s.httpConnections == nil {
		s.httpConnections = make(map[string]*httpConnection)
	}

	s.httpConnections[resource] = c

	return nil
}

func (c *httpConnection) credentialDigest(value string) [32]byte {
	data, _ := json.Marshal(struct {
		Endpoint   string
		Policy     service.RequestPolicy
		Verify     *service.Verification
		Credential string
	}{c.config.BaseURL, c.config.Request, c.config.Verify, value})

	return sha256.Sum256(data)
}

func (c *httpConnection) authenticate(r *http.Request) error {
	if err := c.runtime.driver.Authenticate(r); err != nil {
		return err
	}

	if c.runtime.currentCredential != nil {
		digest := c.credentialDigest(r.Header.Get(c.runtime.header))
		*r = *r.WithContext(context.WithValue(r.Context(), verificationKey{}, digest))
	}

	return nil
}

func (c *httpConnection) remember(result service.VerificationResult, digest [32]byte) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.evidence, c.digest = &result, digest
}

// A response for a superseded managed key must not replace evidence for the
// current key. Compare and publish under the same lock as setup's commit.
func (c *httpConnection) rememberObserved(ctx context.Context, result service.VerificationResult, digest [32]byte) {
	if c.runtime.key != nil && c.runtime.store != nil {
		_ = c.runtime.key.WithCurrentCredential(ctx, func(value string) {
			if c.credentialDigest(value) == digest {
				c.remember(result, digest)
			}
		})

		return
	}

	c.remember(result, digest)
}

func (c *httpConnection) cached(ctx context.Context) *service.VerificationResult {
	c.mu.Lock()

	if c.evidence == nil {
		c.mu.Unlock()

		state := "unknown"
		if c.config.Verify == nil {
			state = "unconfigured"
		}

		return &service.VerificationResult{State: state}
	}

	result, digest := *c.evidence, c.digest
	c.mu.Unlock()

	if c.runtime.currentCredential == nil {
		result.State = "stale"
	} else if value, err := c.runtime.currentCredential(ctx); err != nil || c.credentialDigest(value) != digest {
		result.State = "stale"
	}

	return &result
}

func verificationState(status int, err error) string {
	switch {
	case err != nil:
		return "unavailable"
	case status >= 200 && status < 300:
		return "verified"
	case status == http.StatusUnauthorized:
		return "rejected"
	case status == http.StatusForbidden:
		return "forbidden"
	default:
		return "unavailable"
	}
}

func (c *httpConnection) probe(ctx context.Context, authenticate func(*http.Request) error) (service.VerificationResult, [32]byte, error) {
	if c.config.Verify == nil {
		return service.VerificationResult{State: "unconfigured"}, [32]byte{}, service.ErrVerificationFailed
	}

	digest := c.credentialDigest("")
	status, err := upstream.Probe(ctx, c.config.BaseURL, *c.config.Verify, c.config.Request, func(r *http.Request) error {
		if err := authenticate(r); err != nil {
			return err
		}

		if c.runtime.header != "" {
			digest = c.credentialDigest(r.Header.Get(c.runtime.header))
		}

		return nil
	})

	result := service.VerificationResult{State: verificationState(status, err), CheckedAt: time.Now().UTC(), Method: c.config.Verify.Method, Path: c.config.Verify.Path, StatusCode: status}
	if ctx.Err() != nil {
		return result, digest, ctx.Err()
	}

	if result.State != "verified" {
		return result, digest, service.ErrVerificationFailed
	}

	return result, digest, nil
}

// VerifyAuth explicitly probes one HTTP/provider resource. It never initiates
// consent. Inspection only reports the cached evidence from this server process.
func (s *Server) VerifyAuth(ctx context.Context, resource string) (service.VerificationResult, error) {
	s.mu.Lock()
	c := s.httpConnections[resource]
	s.mu.Unlock()

	if c == nil {
		return service.VerificationResult{}, errors.New("verification requires an HTTP/provider resource")
	}

	return c.verify(ctx)
}

func (c *httpConnection) verify(ctx context.Context) (service.VerificationResult, error) {
	deadline := time.Now().Add(upstream.VerificationTimeout)

	result, digest, err := c.probe(ctx, c.runtime.driver.Authenticate)
	if result.State != "unconfigured" {
		// A managed record lock wait shares the probe's time budget.
		ctx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()

		c.rememberObserved(ctx, result, digest)
	}

	return result, err
}

func (c *httpConnection) observe(ctx context.Context, method string, status int) {
	if status != http.StatusUnauthorized && status != http.StatusForbidden {
		return
	}

	digest, ok := ctx.Value(verificationKey{}).([32]byte)
	if !ok {
		return
	}

	c.rememberObserved(ctx, service.VerificationResult{State: verificationState(status, nil), CheckedAt: time.Now().UTC(), Method: method, StatusCode: status}, digest)
}

func (s *Server) profileVerifiers(id string) []*httpConnection {
	s.mu.Lock()
	defer s.mu.Unlock()

	var resources []string

	for resource, c := range s.httpConnections {
		if s.resourceAuth[resource] == id && c.config.Verify != nil {
			resources = append(resources, resource)
		}
	}

	slices.Sort(resources)

	connections := make([]*httpConnection, 0, len(resources))
	for _, resource := range resources {
		connections = append(connections, s.httpConnections[resource])
	}

	return connections
}

func (s *Server) verifyProfile(ctx context.Context, id string) error {
	var failures []error

	for _, c := range s.profileVerifiers(id) {
		if _, err := c.verify(ctx); err != nil {
			failures = append(failures, err)
		}
	}

	return errors.Join(failures...)
}

// Stage candidate evidence for every affected resource. The returned closure
// is local-only and runs only once the guarded save has succeeded.
func (s *Server) stageKeyEvidence(ctx context.Context, id string, authenticate func(*http.Request) error) (func(), error) {
	type check struct {
		connection *httpConnection
		result     service.VerificationResult
		digest     [32]byte
	}

	var checks []check

	for _, c := range s.profileVerifiers(id) {
		result, digest, err := c.probe(ctx, authenticate)
		if err != nil {
			return nil, err
		}

		checks = append(checks, check{c, result, digest})
	}

	return func() {
		for _, checked := range checks {
			checked.connection.remember(checked.result, checked.digest)
		}
	}, nil
}
