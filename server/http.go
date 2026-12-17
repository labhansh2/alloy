package server

import (
	"errors"
	"net/http"

	gateway "alloy/internal/http/gateway"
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

	if s.httpServices[name] != nil {
		return errors.New("HTTP service already registered")
	}

	runtime, id, err := s.compileAuthLocked("http/"+name, config.BaseURL, config.Auth, service.Policy{})
	if err != nil {
		return err
	}

	connection, err := s.compileHTTP(config, runtime)
	if err != nil {
		return err
	}

	proxy, err := gateway.New(gateway.Config{BaseURL: config.BaseURL, Auth: connection.authenticate, Request: connection.policy, ObserveResponse: connection.observe, Timeout: config.Timeout, MaxRequestBytes: config.MaxRequestBytes})
	if err != nil {
		return err
	}

	if s.httpServices == nil {
		s.httpServices = make(map[string]*gateway.Gateway)
	}

	s.httpServices[name] = proxy
	s.commitAuthLocked(id, "http/"+name, runtime)
	s.commitHTTP("http/"+name, connection)

	return nil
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
	proxy := s.httpServices[name]
	s.mu.Unlock()

	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	if !allowed || proxy == nil {
		http.Error(w, "HTTP access denied", http.StatusForbidden)
		return
	}

	if r.URL.Path == wire.HTTPAccessPath(name) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)

		return
	}

	proxy.ServeHTTP(w, r)
}
