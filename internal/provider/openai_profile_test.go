package provider

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"alloy/credentials"
	upstream "alloy/internal/http"
)

type opaqueProfileStore struct {
	mu    sync.Mutex
	data  []byte
	reads int
}

func (s *opaqueProfileStore) WithRecord(ctx context.Context, work func(credentials.Record) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	return work(s)
}

func (s *opaqueProfileStore) Load() ([]byte, error) {
	s.reads++
	if s.data == nil {
		return nil, os.ErrNotExist
	}

	return append([]byte(nil), s.data...), nil
}

func (s *opaqueProfileStore) Save(data []byte) error {
	s.data = append([]byte(nil), data...)
	return nil
}

func TestBrowserProfileIsolationAndNoFallback(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "must-not-be-used")

	first, second := &opaqueProfileStore{}, &opaqueProfileStore{}

	p, err := NewBrowserProfile(first)
	if err != nil || first.reads != 0 {
		t.Fatalf("constructor read credentials: %v", err)
	}

	other, _ := NewBrowserProfile(second)
	for _, manager := range []*BrowserProfile{p, other} {
		r := httptest.NewRequest("GET", apiURL+"/models", nil)
		if err := manager.Authenticate(r); !errors.Is(err, upstream.ErrLoginRequired) || r.Header.Get("Authorization") != "" {
			t.Fatalf("missing browser credentials fell back: %v", err)
		}
	}

	fixture := newOAuthFixture(t)
	p.manager = fixture.manager(t)

	p.manager.store = profileStore{first}
	if err := p.Login(t.Context(), false, nil); err != nil {
		t.Fatal(err)
	}

	if state, err := p.Inspect(t.Context()); err != nil || state != "ready" {
		t.Fatal(state, err)
	}

	if state, err := other.Inspect(t.Context()); err != nil || state != "setup_required" {
		t.Fatal("other instance gained authority", state, err)
	}

	if err := p.Login(t.Context(), false, func(context.Context, string) error { t.Fatal("valid login reopened browser"); return nil }); err != nil {
		t.Fatal(err)
	}

	if err := p.manager.store.locked(t.Context(), func(record credentialRecord) error {
		saved, err := record.load()
		if err != nil {
			return err
		}
		saved.Token.Expiry = time.Now().Add(-time.Minute)
		return record.save(saved)
	}); err != nil {
		t.Fatal(err)
	}

	if state, err := p.Inspect(t.Context()); err != nil || state != "renewal_required" || fixture.refreshes.Load() != 0 {
		t.Fatal("inspection renewed", state, err)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)

		go func() {
			defer wg.Done()

			r := httptest.NewRequest("GET", apiURL+"/models", nil)
			if err := p.Authenticate(r); err != nil || r.Header.Get("Authorization") != "Bearer renewed-access" {
				t.Error("refresh failed", err)
			}
		}()
	}

	wg.Wait()

	if fixture.refreshes.Load() != 1 {
		t.Fatal("refresh rotation was not coordinated", fixture.refreshes.Load())
	}

	fixture.mu.Lock()
	fixture.subject = "different-subject"
	fixture.mu.Unlock()

	if err := p.Login(t.Context(), true, nil); err == nil {
		t.Fatal("replace switched identity")
	}

	r := httptest.NewRequest("GET", apiURL+"/models", nil)
	if err := p.Authenticate(r); err != nil || r.Header.Get("Authorization") != "Bearer renewed-access" {
		t.Fatal("failed replacement damaged authority", err)
	}
}

func TestBrowserProfileRejectsWrongRecordAndPinsHost(t *testing.T) {
	store := &opaqueProfileStore{data: []byte(`{"mode":"token","token":{"access_token":"legacy-secret"}}`)}

	p, _ := NewBrowserProfile(store)
	if _, err := p.Inspect(t.Context()); err == nil {
		t.Fatal("legacy record silently interpreted")
	}

	if err := p.Login(t.Context(), true, func(context.Context, string) error { t.Fatal("malformed storage prompted"); return nil }); err == nil {
		t.Fatal("malformed storage replaced")
	}

	store.data = nil

	var first string

	if err := p.manager.store.locked(t.Context(), func(record credentialRecord) error {
		var err error
		first, err = record.hostID()
		if err != nil {
			return err
		}
		second, err := record.hostID()
		if second != first {
			t.Fatal("host changed")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	other, _ := NewBrowserProfile(&opaqueProfileStore{})
	if err := other.manager.store.locked(t.Context(), func(record credentialRecord) error {
		second, err := record.hostID()
		if second == first {
			t.Fatal("instances share registration identity")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserProfileInteractionFailureCancelsWithoutLoggingURL(t *testing.T) {
	fixture := newOAuthFixture(t)
	m := fixture.manager(t)
	m.store = profileStore{&opaqueProfileStore{}}
	logs := 0
	m.output = func(string) { logs++ }
	p := &BrowserProfile{manager: m}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	err := p.Login(ctx, false, func(context.Context, string) error { return upstream.ErrLoginRequired })
	if !errors.Is(err, upstream.ErrLoginRequired) || ctx.Err() != nil || logs != 0 {
		t.Fatal("browser refusal was not bounded/private", err, logs)
	}
}
