package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	upstream "alloy/internal/http"
	"alloy/internal/localstate"
	"alloy/mcp"
	"alloy/provider/openai"
	"alloy/server"
	"alloy/service"

	"github.com/gofrs/flock"
)

const verifyManagementPath = "/auth/verify"

// Verification performs bounded upstream I/O; ordinary management exchanges
// remain short. Leave time beyond the probe limit to encode/deliver its result.
func managementTimeout(method, path string) time.Duration {
	if method == http.MethodPost && path == verifyManagementPath {
		return upstream.VerificationTimeout + 5*time.Second
	}

	return time.Second
}

type setupSelection struct {
	Selection string `json:"selection"`
	Revision  string `json:"revision"`
	Replace   bool   `json:"replace,omitempty"`
}

type setupEvent struct {
	ID        string `json:"id,omitempty"`
	Type      string `json:"type"`
	URL       string `json:"url,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
	Message   string `json:"message,omitempty"`
}

type setupReply struct {
	ID    string `json:"id"`
	Value string `json:"value,omitempty"`
}

type setupSession struct {
	mu     sync.Mutex
	action *setupEvent
	reply  chan string
	done   bool
	err    error
	cancel context.CancelFunc
}

func (s *setupSession) ask(ctx context.Context, kind, link string) (string, error) {
	s.mu.Lock()
	s.action = &setupEvent{ID: rand.Text(), Type: kind, URL: link}
	s.mu.Unlock()

	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case reply := <-s.reply:
		return reply, nil
	}
}

func (s *setupSession) event() setupEvent {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.done {
		code := ""
		message := ""

		if s.err != nil {
			code = "unavailable"
			if errors.Is(s.err, service.ErrSetupRequired) {
				code = "setup_required"
			}

			if errors.Is(s.err, service.ErrVerificationFailed) {
				code = "verification_failed"
				message = "configured upstream verification failed; inspect auth status and use alloy verify to retry the check"
			}

			var requirement *mcp.SetupRequirement
			if errors.As(s.err, &requirement) {
				code, message = requirement.Code(), requirement.Error()
			}
		}

		return setupEvent{Type: "done", ErrorCode: code, Message: message}
	}

	if s.action != nil {
		return *s.action
	}

	return setupEvent{Type: "pending"}
}

// setupManagement exposes only local administrative operations. Browser URLs
// and secrets stay in bounded ephemeral sessions, never daemon logs or status.
func setupManagement(ctx context.Context, mux *http.ServeMux, srv *server.Server, cfg config) func() {
	var (
		mu        sync.Mutex
		workers   sync.WaitGroup
		closed    bool
		active    *setupSession
		sessionID string
	)

	find := func(id string) *setupSession {
		mu.Lock()
		defer mu.Unlock()

		if id != sessionID {
			return nil
		}

		return active
	}

	mux.HandleFunc("GET /auth/status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(localAuthStates(r.Context(), srv, cfg))
	})
	mux.HandleFunc("POST "+verifyManagementPath, func(w http.ResponseWriter, r *http.Request) {
		var request setupSelection
		if !readManagementJSON(w, r, &request) {
			return
		}

		if request.Revision != definitionRevision(cfg.Definition) {
			http.Error(w, "definition differs from running revision; apply it first", http.StatusConflict)
			return
		}

		// Override the management server's shorter default only for this
		// explicitly networked operation. Client cancellation still propagates.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(managementTimeout(r.Method, r.URL.Path)))

		result, err := srv.VerifyAuth(r.Context(), request.Selection)
		if err != nil && result.State == "" {
			http.Error(w, "select an HTTP/provider resource", http.StatusBadRequest)
			return
		}

		_ = json.NewEncoder(w).Encode(result)
	})
	mux.HandleFunc("POST /auth/logout", func(w http.ResponseWriter, r *http.Request) {
		var request setupSelection
		if !readManagementJSON(w, r, &request) {
			return
		}

		if request.Revision != definitionRevision(cfg.Definition) {
			http.Error(w, "definition differs from running revision; apply it first", http.StatusConflict)
			return
		}

		affected, err := srv.LogoutAuth(r.Context(), request.Selection)
		if err != nil {
			http.Error(w, "could not remove managed credentials", http.StatusConflict)
			return
		}

		_ = json.NewEncoder(w).Encode(affected)
	})
	mux.HandleFunc("POST /auth/setup", func(w http.ResponseWriter, r *http.Request) {
		var request setupSelection
		if !readManagementJSON(w, r, &request) {
			return
		}

		if request.Revision != definitionRevision(cfg.Definition) {
			http.Error(w, "definition differs from running revision; apply it first", http.StatusConflict)
			return
		}

		mu.Lock()

		if closed {
			mu.Unlock()
			http.Error(w, "management is shutting down", http.StatusServiceUnavailable)

			return
		}

		if active != nil {
			mu.Unlock()
			http.Error(w, "setup session already exists; finish or cancel it", http.StatusConflict)

			return
		}

		setupCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		s := &setupSession{reply: make(chan string, 1), cancel: cancel}
		active, sessionID = s, rand.Text()
		id := sessionID

		workers.Add(1)

		mu.Unlock()

		go func() {
			defer workers.Done()

			err := srv.LoginAuth(setupCtx, service.LoginOptions{Replace: request.Replace,
				ReadSecret: func(ctx context.Context) (string, error) { return s.ask(ctx, "secret", "") },
				OpenBrowser: func(ctx context.Context, link string) error {
					_, err := s.ask(ctx, "browser", link)
					return err
				}}, request.Selection)

			s.mu.Lock()
			s.done, s.err, s.action = true, err, nil
			s.mu.Unlock()

			// An abandoned client cannot retain sensitive material or block the
			// management interface forever. Deletion also releases this waiter.
			<-setupCtx.Done()
			mu.Lock()

			if active == s {
				active, sessionID = nil, ""
			}

			mu.Unlock()
		}()

		_ = json.NewEncoder(w).Encode(map[string]string{"id": id})
	})
	mux.HandleFunc("GET /auth/setup/{id}", func(w http.ResponseWriter, r *http.Request) {
		s := find(r.PathValue("id"))
		if s == nil {
			http.NotFound(w, r)
			return
		}

		_ = json.NewEncoder(w).Encode(s.event())
	})
	mux.HandleFunc("POST /auth/setup/{id}", func(w http.ResponseWriter, r *http.Request) {
		s := find(r.PathValue("id"))
		if s == nil {
			http.NotFound(w, r)
			return
		}

		var reply setupReply
		if !readManagementJSON(w, r, &reply) {
			return
		}

		s.mu.Lock()
		defer s.mu.Unlock()

		if s.done || s.action == nil || reply.ID != s.action.ID || len(reply.Value) > 4096 {
			http.Error(w, "unexpected setup reply", http.StatusConflict)
			return
		}

		s.action = nil
		s.reply <- reply.Value

		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("DELETE /auth/setup/{id}", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()

		if r.PathValue("id") == sessionID && active != nil {
			active.cancel()
			// The setup worker still owns srv.loggingIn until cancellation exits.
			active, sessionID = nil, ""
		}

		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	})

	// Stop admission before waiting, so Add cannot race Wait. Every worker is
	// cancelled by its session or daemon context and joined before shutdown.
	return func() {
		mu.Lock()

		closed = true

		if active != nil {
			active.cancel()
		}

		mu.Unlock()
		workers.Wait()
	}
}

func readManagementJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	d.DisallowUnknownFields()

	if d.Decode(value) != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid management request", http.StatusBadRequest)
		return false
	}

	return true
}

func daemonRunning(ctx context.Context, root, name string) (bool, error) {
	if control(ctx, root, name, "GET", "/status", nil) == nil {
		return true, nil
	}

	dir, err := localstate.Directory(root, name)
	if err != nil {
		return false, err
	}

	l := flock.New(filepath.Join(dir, "daemon.lock"))

	ok, err := l.TryLock()
	if err != nil {
		return false, err
	}

	if !ok {
		return false, errors.New("daemon control is unreachable while its lock is held; refusing competing credential setup")
	}

	return false, l.Unlock()
}

func authStates(ctx context.Context, root string, cfg config) (map[string]service.Status, error) {
	live, err := daemonRunning(ctx, root, cfg.Name)
	if err != nil {
		return nil, err
	}

	states := make(map[string]service.Status)

	if live {
		var running serverView
		if err := control(ctx, root, cfg.Name, "GET", "/status", &running); err != nil {
			return nil, err
		}

		if running.AppliedRevision != definitionRevision(cfg.Definition) {
			return nil, cliFailure("definition_pending", "apply the pending definition before inspecting or changing its authentication")
		}

		err = control(ctx, root, cfg.Name, "GET", "/auth/status", &states)

		return states, err
	}

	srv, err := compose(cfg)
	if err != nil {
		return nil, err
	}

	return localAuthStates(ctx, srv, cfg), nil
}

func localAuthStates(ctx context.Context, srv *server.Server, cfg config) map[string]service.Status {
	states := make(map[string]service.Status)

	selections := make(map[string]string)
	for _, name := range cfg.Resources {
		selections[name], _ = resourceSelection(cfg, name)
	}

	for name := range cfg.Definition.Auth {
		selections["auth/"+name] = name
	}

	for _, selection := range sortedKeys(selections) {
		status, err := srv.AuthStatus(ctx, selections[selection])
		if err != nil {
			status.State = "unavailable"
		}

		states[selection] = status
	}

	return states
}

func (a *app) setupResource(ctx context.Context, cfg config, selection string, replace bool) error {
	id, err := resourceSelection(cfg, selection)
	if err != nil {
		return err
	}

	auth := selectionAuth(cfg, selection)
	if replace && (auth.Driver == "mcp_oauth" || auth.Mode == "mcp_native") {
		return cliFailure("replacement_unsupported", "MCP replacement requires explicit logout followed by setup")
	}

	if !a.interactive() && auth.Driver == "api_key" && auth.Source != nil && auth.Source.Type == "managed" && a.tokenFile(selection) == "" {
		states, err := authStates(ctx, a.root, cfg)
		if err != nil {
			return err
		}

		if replace || states[selection].State != "ready" {
			return cliFailure("setup_required", "provide a private 0600 API-key file through ALLOY_LOGIN_TOKEN_FILE_<RESOURCE> (or ALLOY_LOGIN_TOKEN_FILE for single-resource setup)")
		}
	}

	if a.interactive() {
		states, err := authStates(ctx, a.root, cfg)
		if err != nil {
			return err
		}

		if link := states[selection].Setup.URL; link != "" {
			fmt.Fprintln(a.out, "Create the required API key at "+link)
		}
	}

	if !a.interactive() && (auth.Driver == "oauth" || auth.Driver == openai.SIWCDriver || auth.Driver == "mcp_oauth" || auth.Mode == "mcp_native") {
		states, err := authStates(ctx, a.root, cfg)
		if err != nil {
			return err
		}

		state := states[selection].State
		if replace || (state != "ready" && state != "renewal_required" && state != "not_required") {
			return cliFailure("setup_required", "browser authorization requires an interactive login on this machine; no browser was opened")
		}
	}

	live, err := daemonRunning(ctx, a.root, cfg.Name)
	if err != nil {
		return err
	}

	options := service.LoginOptions{
		Replace:     replace,
		ReadSecret:  func(ctx context.Context) (string, error) { return a.readSetupSecret(ctx, selection) },
		OpenBrowser: a.openSetupBrowser,
	}
	if live {
		return a.remoteSetup(ctx, cfg, id, options)
	}

	if err := rememberAuth(a.root, cfg); err != nil {
		return err
	}

	srv, err := compose(cfg)
	if err != nil {
		return err
	}

	return srv.LoginAuth(ctx, options, id)
}

func (a *app) remoteSetup(ctx context.Context, cfg config, id string, options service.LoginOptions) error {
	var started struct {
		ID string `json:"id"`
	}
	if err := controlValue(ctx, a.root, cfg.Name, "POST", "/auth/setup", setupSelection{Selection: id, Replace: options.Replace, Revision: definitionRevision(cfg.Definition)}, &started); err != nil {
		return err
	}

	if len(started.ID) < 20 || localstate.ValidateName(started.ID) != nil {
		return errors.New("invalid setup session identity")
	}

	path := "/auth/setup/" + started.ID

	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()

		_ = controlValue(cleanup, a.root, cfg.Name, "DELETE", path, nil, nil)
	}()

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		var event setupEvent
		if err := control(ctx, a.root, cfg.Name, "GET", path, &event); err != nil {
			return err
		}

		switch event.Type {
		case "done":
			if event.ErrorCode != "" {
				message := "resource setup did not complete; inspect local auth status and retry explicit setup"
				if event.Message != "" {
					message = event.Message
				}

				code := event.ErrorCode
				if code == "unavailable" {
					code = "setup_unavailable"
				}

				return cliFailure(code, message)
			}

			return nil
		case "browser", "secret":
			reply := setupReply{ID: event.ID}

			var err error
			if event.Type == "browser" {
				err = options.OpenBrowser(ctx, event.URL)
			} else {
				reply.Value, err = options.ReadSecret(ctx)
			}

			if err != nil {
				return err
			}

			if err := controlValue(ctx, a.root, cfg.Name, "POST", path, reply, nil); err != nil {
				return err
			}
		case "pending":
		default:
			return errors.New("invalid setup event")
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func readControl(root, name string) (localstate.Binding, error) {
	if err := localstate.CheckDirectory(root); err != nil {
		return localstate.Binding{}, err
	}

	dir, err := localstate.Directory(root, name)
	if err != nil {
		return localstate.Binding{}, err
	}

	b, err := localstate.ReadPrivateBinding(filepath.Join(dir, "control.json"))
	if err != nil {
		return localstate.Binding{}, err
	}

	resource, err := localstate.Read(root, name)
	if err != nil || b.Generation != resource.Generation || b.Token == resource.Token || b.URL == resource.URL {
		return localstate.Binding{}, errors.New("invalid protected local management binding")
	}

	return b, nil
}

func controlValue(ctx context.Context, root, name, method, path string, input, output any) error {
	binding, err := readControl(root, name)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, managementTimeout(method, path))
	defer cancel()

	var body io.Reader

	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return errors.New("cannot encode management request")
		}

		body = bytes.NewReader(encoded)
	}

	r, err := http.NewRequestWithContext(ctx, method, binding.URL+path, body)
	if err != nil {
		return errors.New("cannot construct management request")
	}

	r.Header.Set("Authorization", "Bearer "+binding.Token)
	r.Header.Set("Content-Type", "application/json")

	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()

	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("management redirects are forbidden") }}

	response, err := client.Do(r)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		return errors.New("local management endpoint is unreachable")
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return errors.New("local management request rejected; check applied revision and local authentication state")
	}

	if output != nil {
		if err := json.NewDecoder(io.LimitReader(response.Body, (1<<20)+1)).Decode(output); err != nil {
			return errors.New("invalid management response")
		}
	}

	return nil
}
