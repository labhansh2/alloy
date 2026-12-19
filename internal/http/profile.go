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

// WithCurrentCredential reads local authority without renewal or upstream I/O.
// For managed keys, use runs while the record is locked and must not access the
// store or perform I/O.
func (p *KeyProfile) WithCurrentCredential(ctx context.Context, use func(string)) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if p.env != "" {
		value := os.Getenv(p.env)
		if ValidateToken(value) != nil {
			return ErrLoginRequired
		}

		use(p.headerValue(value))

		return nil
	}

	return p.store.WithRecord(ctx, func(record credentials.Record) error {
		data, err := record.Load()
		if errors.Is(err, os.ErrNotExist) {
			return ErrLoginRequired
		}

		if err != nil {
			return ErrUnavailable
		}

		value := string(data)
		if ValidateToken(value) != nil {
			return ErrLoginRequired
		}

		use(p.headerValue(value))

		return nil
	})
}

func (p *KeyProfile) Inspect(ctx context.Context) (string, error) {
	err := p.Check(ctx)
	if errors.Is(err, ErrLoginRequired) {
		return "setup_required", nil
	}

	if err != nil {
		return "unavailable", err
	}

	return "ready", nil
}

func (p *KeyProfile) Check(ctx context.Context) error {
	return p.WithCurrentCredential(ctx, func(string) {})
}

func (p *KeyProfile) CurrentCredential(ctx context.Context) (string, error) {
	var value string

	err := p.WithCurrentCredential(ctx, func(current string) { value = current })

	return value, err
}

func (p *KeyProfile) headerValue(value string) string {
	if p.header == "Authorization" {
		return "Bearer " + value
	}

	return value
}

// Login reports whether a new key was saved. Stage runs outside the record lock
// and can return a function to publish local evidence immediately after Save,
// while the record is still locked. The publish function must not perform I/O.
func (p *KeyProfile) Login(
	ctx context.Context, replace bool, read func(context.Context) (string, error),
	stage func(func(*http.Request) error) (publish func(), err error),
) (bool, error) {
	if p.env != "" {
		return false, p.Check(ctx)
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
	if err != nil || (!replace && existed) {
		return false, err
	}

	if err := ctx.Err(); err != nil {
		return false, err
	}

	value, err := read(ctx)
	if err != nil {
		return false, err
	}

	if err := ValidateToken(value); err != nil {
		return false, err
	}

	var publish func()

	if stage != nil {
		publish, err = stage(func(r *http.Request) error {
			r.Header.Set(p.header, p.headerValue(value))

			return nil
		})
		if err != nil {
			return false, err
		}
	}

	saved := false

	err = p.store.WithRecord(ctx, func(record credentials.Record) error {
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

		if err := ctx.Err(); err != nil {
			return err
		}

		if err := record.Save([]byte(value)); err != nil {
			return err
		}

		saved = true

		if publish != nil {
			publish()
		}

		return nil
	})

	if saved {
		// Save takes effect immediately; later cancellation cannot undo it.
		return true, nil
	}

	return false, err
}

func (p *KeyProfile) Authenticate(r *http.Request) error {
	return p.WithCurrentCredential(r.Context(), func(value string) { r.Header.Set(p.header, value) })
}
