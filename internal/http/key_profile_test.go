package http_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"sync"
	"testing"

	"alloy/credentials"
	auth "alloy/internal/http"
)

type memoryStore struct {
	mu   sync.Mutex
	data []byte
}

func (s *memoryStore) WithRecord(ctx context.Context, work func(credentials.Record) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	return work(s)
}
func (s *memoryStore) Load() ([]byte, error) {
	if s.data == nil {
		return nil, os.ErrNotExist
	}

	return append([]byte(nil), s.data...), nil
}
func (s *memoryStore) Save(data []byte) error { s.data = append([]byte(nil), data...); return nil }
func (s *memoryStore) Delete(ctx context.Context) error {
	return s.WithRecord(ctx, func(credentials.Record) error { s.data = nil; return nil })
}

func TestManagedLifecycleAndServicePolicy(t *testing.T) {
	t.Setenv("GOOGLE_API_KEY", "ambient-must-not-be-used")

	store := &memoryStore{}

	key, err := auth.NewKeyProfile(store, "X-Goog-Api-Key", "")
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if !errors.Is(key.Check(ctx), auth.ErrLoginRequired) {
		t.Fatal("missing credential accepted")
	}

	if saved, err := key.Login(ctx, false, func(context.Context) (string, error) { return "managed-key", nil }, nil); err != nil || !saved {
		t.Fatal(err)
	}

	if _, err := key.Login(ctx, true, func(context.Context) (string, error) { return "bad\nkey", nil }, nil); err == nil {
		t.Fatal("invalid login accepted")
	}

	if string(store.data) != "managed-key" {
		t.Fatal("managed record is not the raw key")
	}

	r, _ := http.NewRequest("GET", "https://generativelanguage.googleapis.com/v1?key=node-key&access_token=node-token&keep=yes", nil)
	r.Header.Set("X-Goog-User-Project", "node-billing")

	policy := auth.RequestPolicy{StripQuery: []string{"key", "access_token"}, StripHeaders: []string{"X-Goog-User-Project"}}
	if err := policy.Apply(r); err != nil {
		t.Fatal(err)
	}

	if err := key.Authenticate(r); err != nil {
		t.Fatal(err)
	}

	if r.Header.Get("X-Goog-Api-Key") != "managed-key" || r.Header.Get("X-Goog-User-Project") != "" || r.URL.RawQuery != "keep=yes" {
		t.Fatal("adapter failed to enforce server authority")
	}

	if key.Check(ctx) != nil {
		t.Fatal("saved key unavailable")
	}

	if err := credentials.Delete(ctx, store); err != nil {
		t.Fatal(err)
	}

	if err := key.Authenticate(r); err == nil {
		t.Fatal("logout retained cached authority or used environment")
	}
}
