package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"

	"alloy/credentials"
)

// BoundStore adds configuration binding to new declarative records. Existing
// adapter records keep their formats and are never silently reinterpreted.
func BoundStore(store credentials.Store, binding string) credentials.Store {
	return boundStore{store: store, binding: binding}
}

type boundStore struct {
	store   credentials.Store
	binding string
}
type boundRecord struct {
	credentials.Record
	binding string
}
type boundEnvelope struct {
	Version int    `json:"version"`
	Binding string `json:"binding"`
	Data    []byte `json:"data"`
}

func (s boundStore) WithRecord(ctx context.Context, work func(credentials.Record) error) error {
	return s.store.WithRecord(ctx, func(r credentials.Record) error { return work(boundRecord{r, s.binding}) })
}

func (r boundRecord) Load() ([]byte, error) {
	data, err := r.Record.Load()
	if err != nil {
		return nil, err
	}

	var saved boundEnvelope
	if json.Unmarshal(data, &saved) != nil || saved.Version != 1 || saved.Binding != r.binding {
		return nil, errors.New("credential configuration changed; refusing to reuse saved authority")
	}

	return saved.Data, nil
}

func (r boundRecord) Save(data []byte) error {
	if _, err := r.Load(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	encoded, err := json.Marshal(boundEnvelope{Version: 1, Binding: r.binding, Data: data})
	if err != nil {
		return errors.New("cannot encode credential record")
	}

	return r.Record.Save(encoded)
}

// KeyProfile owns one source and one application. No ambient fallback exists.
type KeyProfile struct {
	store  credentials.Store
	header string
	env    string
}

func NewKeyProfile(store credentials.Store, header, env string) (*KeyProfile, error) {
	if (store == nil) == (env == "") {
		return nil, errors.New("select exactly one credential source")
	}

	if err := ValidateCredentialHeader(header); err != nil {
		return nil, err
	}

	header = http.CanonicalHeaderKey(header)

	return &KeyProfile{store: store, header: header, env: env}, nil
}

func (p *KeyProfile) value(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	if p.env != "" {
		value := os.Getenv(p.env)
		if ValidateToken(value) != nil {
			return "", ErrLoginRequired
		}

		return value, nil
	}

	key := Key{store: p.store, header: p.header}

	return key.load(ctx)
}

func (p *KeyProfile) Inspect(ctx context.Context) (string, error) {
	_, err := p.value(ctx)
	if errors.Is(err, ErrLoginRequired) {
		return "setup_required", nil
	}

	if err != nil {
		return "unavailable", err
	}

	return "ready", nil
}

func (p *KeyProfile) Check(ctx context.Context) error { _, err := p.value(ctx); return err }

// CurrentCredential reads local authority without renewal or upstream I/O.
func (p *KeyProfile) CurrentCredential(ctx context.Context) (string, error) {
	value, err := p.value(ctx)
	if err == nil && p.header == "Authorization" {
		value = "Bearer " + value
	}

	return value, err
}

func (p *KeyProfile) Login(ctx context.Context, replace bool, read func(context.Context) (string, error)) error {
	if p.env != "" {
		return p.Check(ctx)
	}

	var (
		original []byte
		existed  bool
	)

	err := p.store.WithRecord(ctx, func(record credentials.Record) error {
		data, err := record.Load()
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}

		if err != nil {
			return err
		}

		if err := ValidateToken(string(data)); err != nil {
			return ErrUnavailable
		}

		original, existed = bytes.Clone(data), true

		return nil
	})
	if err != nil {
		return err
	}

	if !replace && existed {
		return nil
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	value, err := read(ctx)
	if err != nil {
		return err
	}

	if err := ValidateToken(value); err != nil {
		return err
	}

	return p.store.WithRecord(ctx, func(record credentials.Record) error {
		if err := ctx.Err(); err != nil {
			return err
		}

		data, err := record.Load()

		present := err == nil
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		// Input and verification run without a store lock. Never overwrite a
		// concurrent login or resurrect a credential deleted during setup.
		if present != existed || !bytes.Equal(data, original) {
			return ErrUnavailable
		}

		return record.Save([]byte(value))
	})
}

func (p *KeyProfile) Authenticate(r *http.Request) error {
	value, err := p.value(r.Context())
	if err != nil {
		return err
	}

	if p.header == "Authorization" {
		value = "Bearer " + value
	}

	r.Header.Set(p.header, value)

	return nil
}
