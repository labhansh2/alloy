package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sync/atomic"

	"alloy/credentials"
	upstream "alloy/internal/http"
)

// Native permits only an initial MCP initialize exchange without credentials.
// The response records whether the endpoint is public or requires explicit
// OAuth setup. It never discovers issuers, prompts, or replays an operation.
type Native struct {
	store       credentials.Store
	oauth       *Manager
	logoutEpoch atomic.Uint64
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

// GuardLogout invalidates in-flight observations even if deletion leaves the same
// record bytes (for example, an unknown profile stays absent).
func (n *Native) GuardLogout(remove func() error) error {
	epoch := n.logoutEpoch.Load()
	// Odd epochs mark a deletion in progress.
	if epoch%2 != 0 || !n.logoutEpoch.CompareAndSwap(epoch, epoch+1) {
		return upstream.ErrUnavailable
	}
	defer n.logoutEpoch.Store(epoch + 2)

	return remove()
}

type nativeRequestKey struct{}

type nativeRequest struct {
	owner    *Native
	snapshot []byte
	epoch    uint64
	id       any // Set only for an unknown-mode initialize probe.
}

func (n *Native) Authenticate(r *http.Request) error {
	var saved nativeRecord

	request := nativeRequest{owner: n}

	err := n.store.WithRecord(r.Context(), func(record credentials.Record) error {
		request.epoch = n.logoutEpoch.Load()
		if request.epoch%2 != 0 {
			return upstream.ErrUnavailable
		}

		var err error

		saved, request.snapshot, err = loadNative(record)

		return err
	})
	if err != nil {
		return err
	}

	if saved.Mode == "oauth" {
		return n.oauth.Authenticate(r)
	}

	if saved.Mode == "" {
		request.id = initialization(r)
		if request.id == nil {
			return upstream.ErrLoginRequired
		}
	}

	// Response observation is tied to this exact request and record generation.
	*r = *r.WithContext(context.WithValue(r.Context(), nativeRequestKey{}, request))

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
	} else if request.id != nil && response.StatusCode == http.StatusOK && publicInitialization(response, request.id) {
		mode = "public"
	}

	ctx := response.Request.Context()
	if err := ctx.Err(); err != nil {
		return err
	}

	if mode == "" {
		return nil
	}

	return n.store.WithRecord(ctx, func(record credentials.Record) error {
		saved, current, err := loadNative(record)
		if err != nil {
			return err
		}

		if err := ctx.Err(); err != nil {
			return err
		}

		if n.logoutEpoch.Load() != request.epoch {
			return upstream.ErrUnavailable
		}

		if !bytes.Equal(current, request.snapshot) {
			// Only positive proofs from two initial probes are interchangeable.
			// A challenge or a record changed by setup must never be overwritten.
			if mode == "public" && saved.Mode == "public" {
				return nil
			}

			return upstream.ErrUnavailable
		}

		data, _ := json.Marshal(nativeRecord{Version: 1, Mode: mode})

		return record.Save(data)
	})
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
