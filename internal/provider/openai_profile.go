package provider

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"alloy/credentials"
	upstream "alloy/internal/http"
)

// BrowserProfile reuses the OpenAI account policy with an explicitly injected,
// configuration-bound record. It never consults legacy accounts or API keys.
type BrowserProfile struct{ manager *OpenAI }

func NewBrowserProfile(store credentials.Store) (*BrowserProfile, error) {
	if store == nil {
		return nil, errors.New("OpenAI browser authentication requires managed storage")
	}

	m := NewOpenAI("managed profile", true)
	m.store = profileStore{store}

	return &BrowserProfile{manager: m}, nil
}

func (p *BrowserProfile) Inspect(ctx context.Context) (string, error) {
	state := "setup_required"

	err := p.manager.store.locked(ctx, func(record credentialRecord) error {
		saved, err := record.load()
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}

		if err != nil {
			return err
		}

		if !validBrowserCredential(saved) {
			return nil
		}

		if saved.Token.Expiry.After(time.Now().Add(time.Minute)) {
			state = "ready"
		} else if saved.Token.RefreshToken != "" {
			state = "renewal_required"
		}

		return nil
	})
	if err != nil {
		return "unavailable", upstream.ErrUnavailable
	}

	return state, nil
}

func validBrowserCredential(saved *credential) bool {
	return saved != nil && saved.Mode == "browser" && saved.ClientID != "" && saved.Subject != "" &&
		hasPlanScopes(saved.Scopes) && saved.Token != nil && upstream.ValidateToken(saved.Token.AccessToken) == nil
}

func (p *BrowserProfile) Login(ctx context.Context, replace bool, open func(context.Context, string) error) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	// Browser interaction uses a per-call manager copy; never mutate callbacks
	// observed by concurrent gateway requests or inspection.
	m := p.manager

	var browserError error

	if open != nil {
		callback := open
		open = func(ctx context.Context, link string) error {
			browserError = callback(ctx, link)
			if browserError != nil {
				cancel()
			}

			return browserError
		}
	}

	login := &OpenAI{store: m.store, account: m.account, issuer: m.issuer, endpoint: m.endpoint,
		client: m.client, open: open, output: m.output, getenv: m.getenv}
	if login.open == nil {
		login.open = m.open
	} else {
		login.output = func(string) {}
	}

	err := login.store.locked(ctx, func(record credentialRecord) error {
		saved, err := record.load()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return upstream.ErrUnavailable
		}

		if saved != nil && !validBrowserCredential(saved) {
			return errors.New("invalid OpenAI browser record; explicit logout is required")
		}

		if saved != nil && !replace {
			if saved.Token.Expiry.After(time.Now().Add(time.Minute)) {
				return nil
			}

			if err := login.refresh(ctx, record, saved); err == nil {
				return nil
			} else if !errors.Is(err, upstream.ErrLoginRequired) {
				return err
			}
		}

		// Existing browserLogin pins subject/client identity, including Replace.
		return login.browserLogin(ctx, record)
	})

	if browserError != nil {
		return browserError
	}

	return err
}

func (p *BrowserProfile) Authenticate(r *http.Request) error {
	var token string

	err := p.manager.store.locked(r.Context(), func(record credentialRecord) error {
		saved, err := record.load()
		if errors.Is(err, os.ErrNotExist) {
			return upstream.ErrLoginRequired
		}

		if err != nil {
			return upstream.ErrUnavailable
		}

		if !validBrowserCredential(saved) {
			return upstream.ErrLoginRequired
		}

		if !saved.Token.Expiry.After(time.Now().Add(time.Minute)) {
			if err := p.manager.refresh(r.Context(), record, saved); err != nil {
				return err
			}
		}

		token = saved.Token.AccessToken

		return nil
	})
	if err != nil {
		return err
	}

	r.Header.Set("Authorization", "Bearer "+token)

	return nil
}

// The host registration identity lives inside this profile's encrypted record,
// rather than the legacy shared host-id file. No conversion is implicit.
type profileEnvelope struct {
	Version    int         `json:"version"`
	HostID     string      `json:"host_id"`
	Credential *credential `json:"credential,omitempty"`
}

type profileStore struct{ store credentials.Store }

func (s profileStore) locked(ctx context.Context, work func(credentialRecord) error) error {
	return s.store.WithRecord(ctx, func(record credentials.Record) error {
		return work(profileRecord{record})
	})
}

type profileRecord struct{ record credentials.Record }

func (r profileRecord) read() (profileEnvelope, error) {
	data, err := r.record.Load()
	if errors.Is(err, os.ErrNotExist) {
		return profileEnvelope{Version: 1}, nil
	}

	var saved profileEnvelope
	if err != nil || json.Unmarshal(data, &saved) != nil || saved.Version != 1 || !strings.HasPrefix(saved.HostID, "urn:uuid:") {
		return profileEnvelope{}, upstream.ErrUnavailable
	}

	return saved, nil
}

func (r profileRecord) write(saved profileEnvelope) error {
	data, err := json.Marshal(saved)
	if err != nil {
		return upstream.ErrUnavailable
	}

	return r.record.Save(data)
}

func (r profileRecord) load() (*credential, error) {
	saved, err := r.read()
	if err != nil {
		return nil, err
	}

	if saved.Credential == nil {
		return nil, os.ErrNotExist
	}

	return saved.Credential, nil
}

func (r profileRecord) save(value *credential) error {
	saved, err := r.read()
	if err != nil {
		return err
	}

	saved.Credential = value

	return r.write(saved)
}

func (r profileRecord) hostID() (string, error) {
	saved, err := r.read()
	if err != nil || saved.HostID != "" {
		return saved.HostID, err
	}

	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", upstream.ErrUnavailable
	}

	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	h := hex.EncodeToString(b[:])
	saved.HostID = "urn:uuid:" + h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]

	return saved.HostID, r.write(saved)
}
