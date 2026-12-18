package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"alloy/internal/events"
	"alloy/internal/localstate"
	"alloy/internal/wire"
	"alloy/service"

	"github.com/gofrs/flock"
	"github.com/zalando/go-keyring"
)

func storageHome(t *testing.T) {
	t.Helper()

	home := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(key, home)
	}

	t.Setenv("ALLOY_HOME", filepath.Join(home, "private"))
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
}

func addManagedKey(s *Server) error {
	return s.AddHTTP("key", service.HTTP{BaseURL: "https://example.com", Auth: service.APIKey{Header: "X-Key"}})
}

func checkHistory(t *testing.T, s *Server, want string) {
	t.Helper()

	store, err := s.events.OpenStore(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	records, err := store.History(t.Context(), 10)
	if err != nil {
		t.Fatal(err)
	}

	if want == "" && len(records) == 0 {
		return
	}

	if len(records) != 1 || records[0].Event.ID != want {
		t.Fatalf("expected event %q, got %v", want, records)
	}
}

func saveEvent(t *testing.T, s *Server, id string) {
	t.Helper()

	store, err := s.events.OpenStore(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	if err := store.Publish(t.Context(), wire.Event{ID: id, Subject: "work", Payload: []byte("{}"), PublishedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

func TestNamedStorageRestart(t *testing.T) {
	storageHome(t)

	for _, phase := range []string{"initial", "restart"} {
		t.Run(phase, func(t *testing.T) {
			for _, name := range []string{"Work", "work", "alternate"} {
				s := New(WithName(name))
				if name == "alternate" {
					s = New(WithName("work"), WithStorageNamespace(name))
				}

				if err := addManagedKey(s); err != nil {
					t.Fatal(err)
				}

				if phase == "initial" {
					if err := s.LoginAuth(t.Context(), service.LoginOptions{ReadSecret: func(context.Context) (string, error) { return name + "-secret", nil }}); err != nil {
						t.Fatal(err)
					}
				}

				startServer(t, s)

				if _, err := os.Stat(os.Getenv("ALLOY_HOME")); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("name created discovery state")
				}

				if phase == "initial" {
					checkHistory(t, s, "")
					saveEvent(t, s, name)
				}

				checkHistory(t, s, name)

				key, err := s.authRuntimes["http/key"].currentCredential(t.Context())
				if err != nil || key != name+"-secret" {
					t.Fatalf("wrong credential for %s: %v", name, err)
				}
			}
		})
	}
}

func requireStartupFailure(t *testing.T, s *Server, match string) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	if err := s.Run(ctx); err == nil || !strings.Contains(err.Error(), match) {
		t.Fatalf("expected %q, got %v", match, err)
	}

	select {
	case <-s.Ready():
		t.Fatal("failed startup signaled readiness")
	default:
	}
}

func TestStorageOwnerBeforeRegistrationAndStartup(t *testing.T) {
	storageHome(t)

	s := New(WithStorageNamespace("account.1"), WithName("public"))
	if err := addManagedKey(s); err != nil {
		t.Fatal(err)
	}

	conflict := New(WithName("other"), WithStorageNamespace("account.1"))
	if err := addManagedKey(conflict); err == nil {
		t.Fatal("registered another alias's managed credentials")
	}

	requireStartupFailure(t, conflict, "another alias")
	t.Setenv("ALLOY_HOME", t.TempDir())
	requireStartupFailure(t, s, "Alloy home")

	if err := addManagedKey(New(WithName("public"), WithStorageNamespace("account.1"))); err == nil {
		t.Fatal("reused credentials in a different root")
	}

	separate := New(WithName("public"), WithStorageNamespace("account.2"))
	if err := addManagedKey(separate); err != nil {
		t.Fatal(err)
	}

	startServer(t, separate)
}

func TestHeldStorageLock(t *testing.T) {
	storageHome(t)

	dir, err := localstate.BindStorage(t.Context(), "work", "work")
	if err != nil {
		t.Fatal(err)
	}

	lock := flock.New(filepath.Join(dir, "owner.lock"))
	if ok, err := lock.TryLock(); err != nil || !ok {
		t.Fatalf("hold storage lock: acquired=%v, err=%v", ok, err)
	}
	defer lock.Close()

	s := New(WithName("work"))
	stopped := make(chan error, 1)

	go func() {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()

		stopped <- s.Run(ctx)
	}()

	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("canceled Run: %v", err)
		}
	case <-time.After(3 * time.Second):
		_ = lock.Close()

		<-stopped
		t.Fatal("Run did not stop while the storage lock was held")
	}

	select {
	case <-s.Ready():
		t.Fatal("canceled startup signaled readiness")
	default:
	}

	registered := make(chan error, 1)

	go func() {
		registered <- addManagedKey(New(WithName("work")))
	}()

	select {
	case err := <-registered:
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "server storage lock") {
			t.Fatalf("expected bounded registration lock wait, got %v", err)
		}
	case <-time.After(3 * time.Second):
		_ = lock.Close()

		<-registered
		t.Fatal("registration did not stop while the storage lock was held")
	}
}

func TestStorageRequiresValidLabels(t *testing.T) {
	storageHome(t)

	for _, s := range []*Server{
		New(WithName("../escape")), New(WithStorageNamespace("account")),
		New(WithName("alias"), WithStorageNamespace("")), New(WithName("alias"), WithStorageNamespace("..")),
	} {
		if err := addManagedKey(s); err == nil {
			t.Fatal("accepted invalid registration")
		}

		requireStartupFailure(t, s, "invalid")
	}
}

func TestGlobalEventStoreChoice(t *testing.T) {
	storageHome(t)

	path, err := events.GlobalPath()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("unnamed", func(t *testing.T) {
		s := New()
		startServer(t, s)

		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unnamed database opened at startup")
		}

		saveEvent(t, s, "original")
	})
	requireStartupFailure(t, New(WithName("work")), "SetEventStorePath")
	t.Run("explicit isolated storage", func(t *testing.T) {
		s := New(WithName("work"), WithStorageNamespace("work"))
		startServer(t, s)
		checkHistory(t, s, "")
		saveEvent(t, s, "isolated")
	})

	s := New(WithName("work"))
	startServer(t, s)
	checkHistory(t, s, "isolated")

	legacy := New(WithName("personal"))
	if err := legacy.SetEventStorePath(path); err != nil {
		t.Fatal(err)
	}

	startServer(t, legacy)
	checkHistory(t, legacy, "original")
}
