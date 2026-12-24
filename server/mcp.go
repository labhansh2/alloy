package server

import (
	"errors"
	"net/http"

	mcpproxy "alloy/internal/mcp/proxy"
	"alloy/internal/mcp/stdio"
	"alloy/internal/nodesession"
	"alloy/internal/wire"
	"alloy/mcp"
	"alloy/service"
)

// AddMCP registers a Streamable HTTP endpoint or stdio command before Run. This does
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

	if (config.Command == "") == (config.URL == "") {
		return errors.New("MCP requires exactly one URL or Command")
	}

	settings := mcpproxy.Config{
		Timeout:               config.Timeout,
		MaxRequestBytes:       config.MaxRequestBytes,
		MaxConcurrentRequests: config.MaxConcurrentRequests,
		MaxSessions:           config.MaxSessions,
		SessionTTL:            config.SessionTTL,
	}

	var (
		runtime *authRuntime
		authID  string
		err     error
	)

	if config.Command != "" {
		if config.Auth != nil {
			return errors.New("stdio MCP does not accept HTTP authentication")
		}

		env := make(map[string]string, len(config.Env))
		for key, source := range config.Env {
			if source.Type != "environment" {
				return errors.New("stdio MCP requires explicit environment sources")
			}

			env[key] = source.Env
		}

		settings.Command, err = stdio.Compile(config.Command, config.Args, config.Cwd, env)
		if err != nil {
			return err
		}
	} else {
		if config.Args != nil || config.Env != nil || config.Cwd != "" {
			return errors.New("HTTP MCP does not accept stdio settings")
		}

		if config.Auth == nil {
			config.Auth = mcp.NativeAuthorization{}
		}

		runtime, authID, err = s.compileAuthLocked("mcp/"+name, config.URL, config.Auth, service.Policy{Methods: []string{"api_key", "mcp_oauth", "mcp_native", "none", "custom"}})
		if err != nil {
			return err
		}

		settings.URL = config.URL
		settings.Auth = runtime.driver.Authenticate
		settings.ObserveResponse = runtime.observeMCP
	}

	gateway, err := mcpproxy.New(settings)
	if err != nil {
		return err
	}

	if s.mcps == nil {
		s.mcps = make(map[string]*mcpproxy.Gateway)
	}

	s.mcps[name] = gateway
	if runtime != nil {
		s.commitAuthLocked(authID, "mcp/"+name, runtime)
	}

	return nil
}

func (s *Server) mcpHandler(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" {
		http.Error(w, "browser MCP access is not supported", http.StatusForbidden)
		return
	}

	name := r.PathValue("mcp")

	s.mu.Lock()
	client, ok := s.authenticateLocked(r)
	gateway := s.mcps[name]
	s.mu.Unlock()

	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	if !client.allowsMCP(name) || gateway == nil {
		http.Error(w, "MCP access denied", http.StatusForbidden)
		return
	}

	if r.URL.Path == wire.MCPAccessPath(name) {
		w.Header().Set("Cache-Control", "no-store")

		w.WriteHeader(http.StatusNoContent)

		return
	}

	gateway.ServeHTTP(w, r, mcpproxy.Owner{Key: client.sessionOwner(), Revoked: client.revoked, ExpiresAt: client.expiresAt})
}
