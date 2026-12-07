package auth

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"

	"alloy/credentials"
	upstream "alloy/internal/http"
)

// Native permits only an initial MCP initialize exchange without credentials.
// The response records whether the endpoint is public or requires explicit
// OAuth setup. It never discovers issuers, prompts, or replays an operation.
type Native struct {
	store credentials.Store
	oauth *Manager
}

type nativeRecord struct {
	Version int             `json:"version"`
	Mode    string          `json:"mode"`
	OAuth   json.RawMessage `json:"oauth,omitempty"`
}

func NewNative(config Config) (*Native, error) {
	store := config.Store
	config.Store = nativeOAuthStore{store}

	manager, err := New(config)
	if store == nil || err != nil {
		return nil, errors.New("invalid native MCP authentication configuration")
	}

	return &Native{store: store, oauth: manager}, nil
}

func loadNative(record credentials.Record) (nativeRecord, []byte, error) {
	data, err := record.Load()
	if errors.Is(err, os.ErrNotExist) {
		return nativeRecord{}, nil, nil
	}

	var saved nativeRecord
	if err != nil || json.Unmarshal(data, &saved) != nil || saved.Version != 1 || (saved.Mode != "public" && saved.Mode != "oauth") || (saved.Mode == "public" && len(saved.OAuth) != 0) {
		return nativeRecord{}, nil, upstream.ErrUnavailable
	}

	return saved, data, nil
}

func (n *Native) Inspect(ctx context.Context) (string, error) {
	mode := ""

	err := n.store.WithRecord(ctx, func(record credentials.Record) error {
		saved, _, err := loadNative(record)
		mode = saved.Mode

		return err
	})
	if err != nil {
		return "unavailable", err
	}

	switch mode {
	case "public":
		return "not_required", nil
	case "oauth":
		return n.oauth.Inspect(ctx)
	default:
		return "unknown", nil
	}
}

func (n *Native) Login(ctx context.Context, open func(context.Context, string) error) error {
	state, err := n.Inspect(ctx)
	if err != nil || state == "not_required" {
		return err
	}

	return n.oauth.LoginWithBrowser(ctx, open)
}

type nativeRequestKey struct{}

type nativeRequest struct {
	owner    *Native
	snapshot []byte
	probe    bool
	id       json.RawMessage
}

func (n *Native) Authenticate(r *http.Request) error {
	var (
		saved    nativeRecord
		snapshot []byte
	)

	err := n.store.WithRecord(r.Context(), func(record credentials.Record) error {
		var err error

		saved, snapshot, err = loadNative(record)

		return err
	})
	if err != nil {
		return err
	}

	if saved.Mode == "oauth" {
		return n.oauth.Authenticate(r)
	}

	probe := saved.Mode == ""

	var id json.RawMessage
	if probe {
		id = initialization(r)
		if id == nil {
			return upstream.ErrLoginRequired
		}
	}

	// Response observation is tied to this exact request and record generation.
	*r = *r.WithContext(context.WithValue(r.Context(), nativeRequestKey{}, nativeRequest{n, snapshot, probe, id}))

	return nil
}

// initialization recognizes one unambiguous initialization object, not a batch
// or an application/tool operation. Reading restores the forwarded body.
func initialization(r *http.Request) json.RawMessage {
	if r.Method != http.MethodPost || r.Header.Get("Mcp-Session-Id") != "" || r.Body == nil {
		return nil
	}

	methods := r.Header.Values("Mcp-Method")
	if len(methods) > 1 || len(methods) == 1 && methods[0] != "initialize" || len(r.Header.Values("Mcp-Name")) != 0 {
		return nil
	}

	for name := range r.Header {
		if strings.HasPrefix(http.CanonicalHeaderKey(name), "Mcp-Param-") {
			return nil
		}
	}

	data, err := io.ReadAll(io.LimitReader(r.Body, (1<<20)+1))
	_ = r.Body.Close()

	r.Body = io.NopCloser(bytes.NewReader(data))
	if err != nil || len(data) > 1<<20 {
		return nil
	}

	d := json.NewDecoder(bytes.NewReader(data))

	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return nil
	}

	fields := make(map[string]json.RawMessage)

	for d.More() {
		key, err := d.Token()

		name, ok := key.(string)
		if err != nil || !ok || fields[name] != nil {
			return nil
		}

		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil
		}

		fields[name] = value
	}

	if end, err := d.Token(); err != nil || end != json.Delim('}') {
		return nil
	}

	if _, err := d.Token(); err != io.EOF {
		return nil
	}

	var method, version string
	if json.Unmarshal(fields["method"], &method) == nil && method == "initialize" &&
		json.Unmarshal(fields["jsonrpc"], &version) == nil && version == "2.0" &&
		len(fields["id"]) != 0 && string(fields["id"]) != "null" {
		return fields["id"]
	}

	return nil
}

// ObserveResponse runs before MCP response headers/session IDs are exposed.
// Authentication challenges are persisted but never passed downstream as a
// browser login prompt. Public -> OAuth transitions fail closed on later calls.
func (n *Native) ObserveResponse(response *http.Response) error {
	if response.Request == nil {
		return nil
	}

	request, ok := response.Request.Context().Value(nativeRequestKey{}).(nativeRequest)
	if !ok || request.owner != n {
		return nil
	}

	mode := ""
	if response.StatusCode == http.StatusUnauthorized {
		mode = "oauth"
	} else if request.probe && response.StatusCode == http.StatusOK && publicInitialization(response, request.id) {
		mode = "public"
	}

	if mode == "" {
		return nil
	}

	return n.store.WithRecord(response.Request.Context(), func(record credentials.Record) error {
		_, current, err := loadNative(record)
		if err != nil {
			return err
		}

		if !bytes.Equal(current, request.snapshot) {
			return upstream.ErrUnavailable // Setup/logout raced this response.
		}

		data, _ := json.Marshal(nativeRecord{Version: 1, Mode: mode})

		return record.Save(data)
	})
}

type replayBody struct {
	io.Reader
	io.Closer
}

// Confirm an actual initialize result, not merely an HTTP 200 error document.
// Preserve every consumed byte and SSE framing for the native downstream SDK.
func publicInitialization(response *http.Response, id json.RawMessage) bool {
	if response.Body == nil {
		return false
	}

	body := response.Body

	var data []byte

	contentType := strings.Split(response.Header.Get("Content-Type"), ";")[0]
	switch contentType {
	case "application/json":
		data, _ = io.ReadAll(io.LimitReader(body, (1<<20)+1))
		response.Body = replayBody{Reader: io.MultiReader(bytes.NewReader(data), body), Closer: body}
	case "text/event-stream":
		reader := bufio.NewReaderSize(body, 4096)

		var (
			prefix  bytes.Buffer
			event   bytes.Buffer
			partial bytes.Buffer
		)

		for prefix.Len() <= 1<<20 {
			line, err := reader.ReadSlice('\n')
			prefix.Write(line)
			partial.Write(line)

			if err == bufio.ErrBufferFull {
				continue
			}

			if err != nil {
				break
			}

			trimmed := strings.TrimRight(partial.String(), "\r\n")
			partial.Reset()

			if strings.HasPrefix(trimmed, "data:") {
				event.WriteString(strings.TrimPrefix(strings.TrimPrefix(trimmed, "data:"), " "))
				event.WriteByte('\n')
			}

			if trimmed == "" && event.Len() > 0 {
				data = event.Bytes()
				break
			}
		}

		response.Body = replayBody{Reader: io.MultiReader(bytes.NewReader(prefix.Bytes()), reader), Closer: body}
	default:
		return false
	}

	var result struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   json.RawMessage `json:"error"`
		Result  struct {
			ProtocolVersion string         `json:"protocolVersion"`
			Capabilities    map[string]any `json:"capabilities"`
			ServerInfo      struct {
				Name string `json:"name"`
			} `json:"serverInfo"`
		} `json:"result"`
	}

	return len(data) <= 1<<20 && json.Unmarshal(data, &result) == nil && result.JSONRPC == "2.0" &&
		bytes.Equal(bytes.TrimSpace(result.ID), bytes.TrimSpace(id)) && len(result.Error) == 0 &&
		result.Result.ProtocolVersion != "" && result.Result.Capabilities != nil && result.Result.ServerInfo.Name != ""
}

type nativeOAuthStore struct{ store credentials.Store }

func (s nativeOAuthStore) WithRecord(ctx context.Context, work func(credentials.Record) error) error {
	return s.store.WithRecord(ctx, func(record credentials.Record) error {
		return work(nativeOAuthRecord{record})
	})
}

type nativeOAuthRecord struct{ record credentials.Record }

func (r nativeOAuthRecord) Load() ([]byte, error) {
	saved, _, err := loadNative(r.record)
	if err != nil {
		return nil, err
	}

	if len(saved.OAuth) == 0 {
		return nil, os.ErrNotExist
	}

	return saved.OAuth, nil
}

func (r nativeOAuthRecord) Save(data []byte) error {
	if _, _, err := loadNative(r.record); err != nil {
		return err
	}

	encoded, err := json.Marshal(nativeRecord{Version: 1, Mode: "oauth", OAuth: data})
	if err != nil {
		return upstream.ErrUnavailable
	}

	return r.record.Save(encoded)
}
