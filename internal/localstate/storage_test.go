package localstate

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStorageRejectsLockSymlink(t *testing.T) {
	home := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "AppData", "ALLOY_HOME"} {
		t.Setenv(key, home)
	}

	dir, err := BindStorage(t.Context(), "work", "work")
	if err != nil {
		t.Fatal(err)
	}

	lockPath := filepath.Join(dir, "owner.lock")
	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(home, "must-not-create")
	if err := os.Symlink(target, lockPath); err != nil {
		t.Fatal(err)
	}

	if _, err := BindStorage(t.Context(), "work", "work"); err == nil || !strings.Contains(err.Error(), "lock must be a private regular file") {
		t.Fatalf("expected symlink rejection, got %v", err)
	}

	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected lock symlink target state: %v", err)
	}
}

func TestCompetingStorageOwners(t *testing.T) {
	if alias := os.Getenv("ALLOY_TEST_STORAGE_ALIAS"); alias != "" {
		if _, err := BindStorage(t.Context(), alias, "account"); err != nil {
			t.Fatal(err)
		}

		return
	}

	home := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "AppData", "ALLOY_HOME"} {
		t.Setenv(key, home)
	}

	type result struct {
		alias  string
		output string
		err    error
	}

	results := make(chan result, 2)

	for _, alias := range []string{"first", "second"} {
		go func() {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCompetingStorageOwners$")

			cmd.Env = append(os.Environ(), "ALLOY_TEST_STORAGE_ALIAS="+alias)

			output, err := cmd.CombinedOutput()
			results <- result{alias, string(output), err}
		}()
	}

	a, b := <-results, <-results
	if a.err != nil {
		a, b = b, a
	}

	if a.err != nil || b.err == nil || !strings.Contains(b.output, "another alias") {
		t.Fatalf("ownership race: %+v / %+v", a, b)
	}

	dir, err := BindStorage(t.Context(), a.alias, "account")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "owner"), nil, 0600); err != nil {
		t.Fatal(err)
	}

	if _, err := BindStorage(t.Context(), a.alias, "account"); err == nil {
		t.Fatal("overwrote damaged ownership record")
	}

	if err := os.Remove(filepath.Join(dir, "owner")); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "events.sqlite"), nil, 0600); err != nil {
		t.Fatal(err)
	}

	if _, err := BindStorage(t.Context(), a.alias, "account"); err == nil {
		t.Fatal("adopted an unowned database")
	}
}
