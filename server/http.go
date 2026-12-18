package server

import (
	"errors"
	"net/http"

	"alloy/internal/nodesession"
	"alloy/internal/wire"
	"alloy/service"
)

// AddHTTP registers a native HTTP API, without login, network I/O, or grants.
func (s *Server) AddHTTP(name string, config service.HTTP) error {
	if err := nodesession.ValidateName(name); err != nil || name == "." || name == ".." {
		return errors.New("invalid HTTP service name")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started || s.loggingIn {
		return errors.New("HTTP services must be registered before Run")
	}

	resource := "http/" + name
	if s.httpConnections[resource] != nil {
		return errors.New("HTTP service already registered")
	}

	runtime, id, err := s.compileAuthLocked(resource, config.BaseURL, config.Auth, service.Policy{})
	if err != nil {
		return err
	}

	return s.registerHTTPLocked(resource, config, id, runtime)
}

func (s *Server) httpHandler(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		http.Error(w, "browser HTTP access is not supported", http.StatusForbidden)
		return
	}

	name := r.PathValue("service")

	s.mu.Lock()
	client, ok := s.clientLocked(r)
	allowed := client.local || client.http[name]
	connection := s.httpConnections["http/"+name]
	s.mu.Unlock()

	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	if !allowed || connection == nil {
		http.Error(w, "HTTP access denied", http.StatusForbidden)
		return
	}

	if r.URL.Path == wire.HTTPAccessPath(name) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)

		return
	}

	connection.gateway.ServeHTTP(w, r)
}
