package server

import (
	"alloy/internal/nodesession"
	"alloy/internal/wire"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"alloy/harness"
)

type harnessProfile struct {
	provider string
	mcp      []string
	body     []byte
}

// AddHarnessProfile registers a named native harness configuration before Run.
// Referenced provider and MCP connections must already exist. A profile grants
// no access, runs no harness, and does not provision a workspace or session.
func (s *Server) AddHarnessProfile(name string, profile harness.Profile) error {
	if !nodesession.ValidResourceName(name) {
		return errors.New("invalid harness profile name")
	}

	if err := profile.Validate(); err != nil {
		return err
	}

	body, err := json.Marshal(profile)
	if err != nil {
		return err
	}

	if len(body) > wire.MaxProfileBytes {
		return errors.New("harness profile exceeds 64 KiB")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started || s.loggingIn {
		return errors.New("harness profiles must be registered before Run and outside login")
	}

	if _, exists := s.harnessProfiles[name]; exists {
		return errors.New("harness profile already registered")
	}

	if s.httpConnections["provider/"+profile.Provider] == nil {
		return errors.New("harness profile references an unregistered provider")
	}

	for _, name := range profile.MCP {
		if s.mcps[name] == nil {
			return errors.New("harness profile references an unregistered MCP connection")
		}
	}

	if s.harnessProfiles == nil {
		s.harnessProfiles = make(map[string]harnessProfile)
	}

	s.harnessProfiles[name] = harnessProfile{provider: profile.Provider, mcp: slices.Clone(profile.MCP), body: body}

	return nil
}

func (s *Server) harnessProfileHandler(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		http.Error(w, "browser harness profile access is not supported", http.StatusForbidden)
		return
	}

	name := r.PathValue("profile")

	s.mu.Lock()
	client, ok := s.clientLocked(r)
	profile := s.harnessProfiles[name]
	s.mu.Unlock()

	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	if profile.body == nil || (!client.local && (!client.harnessProfiles[name] || !client.providers[profile.provider])) {
		http.Error(w, "harness profile access denied", http.StatusForbidden)
		return
	}

	for _, name := range profile.mcp {
		if !client.local && !client.mcp[name] {
			http.Error(w, "harness profile access denied", http.StatusForbidden)
			return
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(profile.body)
}
