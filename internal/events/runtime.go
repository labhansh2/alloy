package events

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Runtime owns the event store and wakes listeners when deliveries change.
type Runtime struct {
	path string

	mu      sync.Mutex
	store   *Store
	changed chan struct{}
	closed  bool
}

// NewRuntime prepares the event runtime without opening the database.
func NewRuntime(path string) *Runtime {
	return &Runtime{path: path, changed: make(chan struct{})}
}

// GlobalPath is the unnamed server default and the pre-isolation database.
func GlobalPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("locate event store: %w", err)
	}

	return filepath.Join(dir, "alloy", "events", "events.sqlite"), nil
}

func (r *Runtime) OpenStore(ctx context.Context) (*Store, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return nil, errors.New("event store is closed")
	}

	if r.store != nil {
		return r.store, nil
	}

	path := r.path
	if path == "" {
		var err error

		path, err = GlobalPath()
		if err != nil {
			return nil, err
		}
	}

	store, err := Open(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("open event store: %w", err)
	}

	r.store = store

	return store, nil
}

func (r *Runtime) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.closed = true
	if r.store != nil {
		return r.store.Close()
	}

	return nil
}

func (r *Runtime) Changes() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.changed
}

func (r *Runtime) Notify() {
	r.mu.Lock()
	defer r.mu.Unlock()

	close(r.changed)
	r.changed = make(chan struct{})
}
