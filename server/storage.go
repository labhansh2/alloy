package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"alloy/internal/events"
	"alloy/internal/localstate"
)

// WithName sets the server alias and default storage namespace. It grants no
// access and does not publish the server.
func WithName(name string) Option {
	return func(s *Server) { s.alias = name }
}

// WithStorageNamespace selects a stable managed credential and event namespace
// independently of WithName. Reuse it with the same alias and Alloy home.
func WithStorageNamespace(namespace string) Option {
	return func(s *Server) {
		s.namespace = namespace
		s.namespaceSet = true
	}
}

// Called under s.mu during registration or after registration closes in Run.
func (s *Server) bindStorage(ctx context.Context) error {
	if s.alias == "" && !s.namespaceSet {
		return nil
	}

	dir, err := localstate.BindStorage(ctx, s.alias, s.namespace)
	if err != nil {
		return err
	}

	if s.storageDir != "" && s.storageDir != dir {
		return errors.New("user config directory changed during server configuration")
	}

	s.storageDir = dir

	return nil
}

func (s *Server) resolveEventPath(ctx context.Context) (string, error) {
	if err := s.bindStorage(ctx); err != nil {
		return "", err
	}

	if s.eventPath != "" || s.storageDir == "" {
		return s.eventPath, nil
	}

	path := filepath.Join(s.storageDir, "events.sqlite")

	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return "", errors.New("named event database must be a private regular file")
		}

		return path, nil
	}

	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	if !s.namespaceSet {
		legacy, err := events.GlobalPath()
		if err != nil {
			return "", err
		}

		if _, err := os.Lstat(legacy); err == nil {
			return "", fmt.Errorf("existing global event store: use SetEventStorePath(%q) to reopen it or WithStorageNamespace to select isolated storage", legacy)
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}

	return path, nil
}
