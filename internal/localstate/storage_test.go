package localstate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompetingStorageOwners(t *testing.T) {
	if alias := os.Getenv("ALLOY_TEST_STORAGE_ALIAS"); alias != "" {
		if _, err := BindStorage(alias, "account"); err != nil {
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

	dir, err := BindStorage(a.alias, "account")
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "owner"), nil, 0600); err != nil {
		t.Fatal(err)
	}

	if _, err := BindStorage(a.alias, "account"); err == nil {
		t.Fatal("overwrote damaged ownership record")
	}

	if err := os.Remove(filepath.Join(dir, "owner")); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "events.sqlite"), nil, 0600); err != nil {
		t.Fatal(err)
	}

	if _, err := BindStorage(a.alias, "account"); err == nil {
		t.Fatal("adopted an unowned database")
	}
}
