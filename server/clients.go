package server

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"time"

	"alloy/internal/nodesession"
)

// Client binds a protected Alloy token to explicit permissions.
// The token must contain at least 32 non-whitespace ASCII characters; generate
// it randomly and pass it through protected configuration, never command args.
type Client struct {
	Token     string `json:"-"`
	Providers []string
	// HTTP grants connection-wide native HTTP access, separately from providers/MCP.
	HTTP []string
	// MCP grants connection-wide access, including future upstream features.
	MCP []string
	// HarnessProfiles grants access to named profiles, independently of their dependencies.
	HarnessProfiles []string
	Events          EventGrants
	// A zero expiry lasts until revocation or process exit.
	ExpiresAt time.Time
}

// EventGrants authorizes exact subjects independently for each direction.
type EventGrants struct {
	Publish   []string
	Subscribe []string
}

func (c Client) String() string {
	return "server.Client{credentials:redacted}"
}

func (c Client) GoString() string {
	return c.String()
}

// A principal snapshots identity and immutable grants at request admission.
type principal struct {
	name      string
	domain    string
	expiresAt time.Time
	grants    clientGrants
}

const (
	localDomain  = "local"
	scopedDomain = "scoped"
)

// The domain comes from authentication. Only local inboxes partition the
// shared principal by label; native MCP clients can omit the label entirely.
func ownerKey(domain, name string) string {
	return domain + ":" + name
}

func (p principal) sessionOwner() string {
	if p.domain == localDomain {
		return localDomain
	}

	return p.inboxOwner()
}

func (p principal) inboxOwner() string {
	return ownerKey(p.domain, p.name)
}

type clientGrants struct {
	all             bool
	providers       map[string]bool
	http            map[string]bool
	mcp             map[string]bool
	harnessProfiles map[string]bool
	publishEvents   map[string]bool
	subscribeEvents map[string]bool
}

// AddClient registers a named client and its resource and event grants before Run.
// Tokens are stored as hashes, never returned by discovery or used upstream.
func (s *Server) AddClient(name string, config Client) error {
	if err := nodesession.ValidateName(name); err != nil {
		return err
	}

	if len(config.Token) < 32 || len(config.Token) > 4096 {
		return errors.New("client token must contain 32–4096 non-whitespace ASCII characters")
	}

	for _, c := range config.Token {
		if c < 33 || c > 126 {
			return errors.New("invalid client token")
		}
	}

	if !config.ExpiresAt.IsZero() && !config.ExpiresAt.After(time.Now()) {
		return errors.New("client expiry must be in the future")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started || s.loggingIn {
		return errors.New("clients must be registered before Run")
	}

	digest := sha256.Sum256([]byte(config.Token))
	if s.localEnabled && digest == s.localDigest {
		return errors.New("client token conflicts with full-access local credential")
	}

	for hash, existing := range s.clients {
		if hash == digest || existing.name == name {
			return errors.New("client name or token already registered")
		}
	}

	providerGrants := make(map[string]bool, len(config.Providers))

	httpGrants := make(map[string]bool, len(config.HTTP))
	for _, name := range config.HTTP {
		if s.httpConnections["http/"+name] == nil {
			return errors.New("client requests an unregistered HTTP service")
		}

		httpGrants[name] = true
	}

	for _, name := range config.Providers {
		if s.httpConnections["provider/"+name] == nil {
			return errors.New("client requests an unregistered provider")
		}

		providerGrants[name] = true
	}

	mcpGrants := make(map[string]bool, len(config.MCP))
	for _, name := range config.MCP {
		if s.mcps[name] == nil {
			return errors.New("client requests an unregistered MCP connection")
		}

		mcpGrants[name] = true
	}

	profiles := make(map[string]bool, len(config.HarnessProfiles))
	for _, name := range config.HarnessProfiles {
		if _, exists := s.harnessProfiles[name]; !exists {
			return errors.New("client requests an unregistered harness profile")
		}

		profiles[name] = true
	}

	publishEvents, err := eventGrants(config.Events.Publish)
	if err != nil {
		return err
	}

	subscribeEvents, err := eventGrants(config.Events.Subscribe)
	if err != nil {
		return err
	}

	if s.clients == nil {
		s.clients = make(map[[32]byte]principal)
	}

	s.clients[digest] = principal{
		name:      name,
		domain:    scopedDomain,
		expiresAt: config.ExpiresAt,
		grants: clientGrants{
			providers:       providerGrants,
			http:            httpGrants,
			mcp:             mcpGrants,
			harnessProfiles: profiles,
			publishEvents:   publishEvents,
			subscribeEvents: subscribeEvents,
		},
	}

	return nil
}

// RevokeClient prevents new authenticated sessions and resource or event requests.
// It does not undo or cancel requests already admitted, or disconnect the
// handshake-only session, which grants no resource or event access.
func (s *Server) RevokeClient(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	for digest, client := range s.clients {
		if client.name == name {
			delete(s.clients, digest)
			return true
		}
	}

	return false
}

func (s *Server) authenticate(r *http.Request) (principal, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.authenticateLocked(r)
}

func (s *Server) authenticateLocked(r *http.Request) (principal, bool) {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		return principal{}, false
	}

	digest := sha256.Sum256([]byte(strings.TrimPrefix(header, "Bearer ")))
	if s.localEnabled && digest == s.localDigest {
		name := r.Header.Get("X-Alloy-Node")
		if name == "" {
			name = "local"
		}

		if nodesession.ValidateName(name) != nil {
			return principal{}, false
		}

		return principal{name: name, domain: localDomain, grants: clientGrants{all: true}}, true
	}

	client, ok := s.clients[digest]
	if !ok || (!client.expiresAt.IsZero() && !time.Now().Before(client.expiresAt)) {
		return principal{}, false
	}

	return client, true
}

func (p principal) allowsHTTP(name string) bool {
	return p.grants.all || p.grants.http[name]
}

func (p principal) allowsProvider(name string) bool {
	return p.grants.all || p.grants.providers[name]
}

func (p principal) allowsMCP(name string) bool {
	return p.grants.all || p.grants.mcp[name]
}

func (p principal) allowsProfile(name string, profile harnessProfile) bool {
	if !(p.grants.all || p.grants.harnessProfiles[name]) || !p.allowsProvider(profile.provider) {
		return false
	}

	for _, dependency := range profile.mcp {
		if !p.allowsMCP(dependency) {
			return false
		}
	}

	return true
}

func (p principal) allowsPublish(subject string) bool {
	return p.grants.all || p.grants.publishEvents[subject]
}

func (p principal) allowsSubscribe(subject string) bool {
	return p.grants.all || p.grants.subscribeEvents[subject]
}

func (p principal) pollDeadline(deadline time.Time) time.Time {
	if !p.expiresAt.IsZero() && p.expiresAt.Before(deadline) {
		return p.expiresAt
	}

	return deadline
}
