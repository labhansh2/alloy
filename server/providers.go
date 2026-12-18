package server

import (
	"errors"
	"net/http"

	upstream "alloy/internal/http"
	"alloy/internal/nodesession"
	"alloy/internal/wire"
	"alloy/provider"
)

// AddProvider registers a common HTTP connection with independent provider
// grants. Registration never reads credentials, opens a browser, or contacts an upstream.
func (s *Server) AddProvider(name string, config provider.Config) error {
	if err := nodesession.ValidateName(name); err != nil || name == "." || name == ".." {
		return errors.New("invalid provider name")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started || s.loggingIn {
		return errors.New("providers must be registered before Run")
	}

	resource := "provider/" + name
	if s.httpConnections[resource] != nil {
		return errors.New("provider already registered")
	}

	runtime, authID, err := s.compileAuthLocked(resource, config.BaseURL, config.Auth, config.AuthPolicy)
	if err != nil {
		return err
	}

	config.Request, err = upstream.MergePolicy(config.RequiredRequest, config.Request)
	if err != nil {
		return err
	}

	return s.registerHTTPLocked(resource, config.HTTP, authID, runtime)
}

func (s *Server) providerHandler(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		http.Error(w, "browser provider access is not supported", http.StatusForbidden)
		return
	}

	name := r.PathValue("provider")

	s.mu.Lock()
	client, ok := s.clientLocked(r)
	allowed := client.local || client.providers[name]
	connection := s.httpConnections["provider/"+name]
	s.mu.Unlock()

	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	if !allowed || connection == nil {
		http.Error(w, "provider access denied", http.StatusForbidden)
		return
	}

	if r.URL.Path == wire.ProviderAccessPath(name) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)

		return
	}

	connection.gateway.ServeHTTP(w, r)
}
