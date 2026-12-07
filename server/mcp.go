package server

import (
	"context"
	"errors"
	"net/http"

	mcpproxy "alloy/internal/mcp/proxy"
	mcpwire "alloy/internal/mcp/wire"
	"alloy/internal/nodesession"
	"alloy/mcp"
	"alloy/service"
)

type mcpSetup struct {
	check func(context.Context) error
	login func(context.Context, mcp.LoginOptions) error
}

// AddMCP registers one native Streamable HTTP upstream before Run. This does
// not grant access or inspect its catalog. No processes or login flows start.
func (s *Server) AddMCP(name string, config mcp.Config) error {
	if err := nodesession.ValidateName(name); err != nil || name == "." || name == ".." {
		return errors.New("invalid MCP name")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started || s.loggingIn {
		return errors.New("MCP connections must be registered before Run")
	}

	if s.mcps[name] != nil {
		return errors.New("MCP connection already registered")
	}

	var (
		runtime *authRuntime
		authID  string
	)

	if config.Authentication != nil {
		if config.Auth != nil || config.CheckAuth != nil || config.Login != nil {
			return errors.New("declarative authentication cannot be combined with legacy callbacks")
		}

		var err error

		runtime, authID, err = s.compileAuthLocked("mcp/"+name, config.URL, config.Authentication, service.Policy{Methods: []string{"api_key", "mcp_oauth", "mcp_native", "none", "custom"}})
		if err != nil {
			return err
		}

		config.Auth = runtime.driver.Authenticate
	}

	var observe func(*http.Response) error

	if runtime != nil {
		if observer, ok := runtime.driver.(interface{ ObserveResponse(*http.Response) error }); ok {
			observe = observer.ObserveResponse
		}
	}

	gateway, err := mcpproxy.New(mcpproxy.Config{
		URL:                   config.URL,
		Auth:                  config.Auth,
		ObserveResponse:       observe,
		Timeout:               config.Timeout,
		MaxRequestBytes:       config.MaxRequestBytes,
		MaxConcurrentRequests: config.MaxConcurrentRequests,
		MaxSessions:           config.MaxSessions,
		SessionTTL:            config.SessionTTL,
	})
	if err != nil {
		return err
	}

	if s.mcps == nil {
		s.mcps = make(map[string]*mcpproxy.Gateway)
		s.mcpSetups = make(map[string]mcpSetup)
	}

	s.mcps[name] = gateway
	if runtime != nil {
		s.commitAuthLocked(authID, "mcp/"+name, runtime)
	}

	s.mcpSetups[name] = mcpSetup{check: config.CheckAuth, login: config.Login}

	return nil
}

func (s *Server) mcpHandler(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		http.Error(w, "browser MCP access is not supported", http.StatusForbidden)
		return
	}

	name := r.PathValue("mcp")

	s.mu.Lock()
	client, ok := s.clientLocked(r)
	allowed := client.local || client.mcp[name]
	gateway := s.mcps[name]
	s.mu.Unlock()

	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	if !allowed || gateway == nil {
		http.Error(w, "MCP access denied", http.StatusForbidden)
		return
	}

	if r.URL.Path == mcpwire.AccessPath(name) {
		w.Header().Set("Cache-Control", "no-store")

		if r.URL.Query().Get("public") == "true" {
			endpoint, err := s.PublicMCPURL(name)
			if err != nil {
				http.Error(w, "MCP tunnel is not ready; enable a tunnel on the server", http.StatusServiceUnavailable)
				return
			}

			w.Header().Set(mcpwire.EndpointHeader, endpoint)
		}

		w.WriteHeader(http.StatusNoContent)

		return
	}

	gateway.ServeHTTP(w, r, client.name)
}
