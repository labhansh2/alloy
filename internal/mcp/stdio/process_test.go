package stdio

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChildEnvironmentAddsSafeDefaultsWithoutInheritingAmbientValues(t *testing.T) {
	home := t.TempDir()
	first := filepath.Join(home, "bin")
	second := filepath.Join(home, "tools")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", strings.Join([]string{first, ".", "", second, first}, string(os.PathListSeparator)))
	t.Setenv("STDIO_TEST_SECRET", "do-not-inherit")

	env, err := childEnvironment(map[string]string{"EXPLICIT_VALUE": "STDIO_TEST_SECRET"})
	if err != nil {
		t.Fatal(err)
	}

	got := make(map[string]string, len(env))
	for _, entry := range env {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			t.Fatalf("invalid environment entry %q", entry)
		}

		got[key] = value
	}

	if got["HOME"] != home {
		t.Fatalf("HOME default = %q, want %q", got["HOME"], home)
	}

	if os.PathSeparator == '\\' && got["USERPROFILE"] != home {
		t.Fatalf("USERPROFILE default = %q, want %q", got["USERPROFILE"], home)
	}

	if os.PathSeparator != '\\' {
		if _, ok := got["USERPROFILE"]; ok {
			t.Fatal("USERPROFILE should only be added on Windows")
		}
	}

	wantPath := strings.Join([]string{first, second}, string(os.PathListSeparator))
	if got["PATH"] != wantPath {
		t.Fatalf("PATH = %q, want %q", got["PATH"], wantPath)
	}

	if got["EXPLICIT_VALUE"] != "do-not-inherit" {
		t.Fatalf("explicit binding = %q, want %q", got["EXPLICIT_VALUE"], "do-not-inherit")
	}

	if _, ok := got["STDIO_TEST_SECRET"]; ok {
		t.Fatal("ambient variable was inherited instead of requiring an explicit binding")
	}
}

func TestChildEnvironmentExplicitBindingsOverrideDefaults(t *testing.T) {
	defaultHome := t.TempDir()
	overrideHome := t.TempDir()
	overridePath := filepath.Join(t.TempDir(), "custom-bin")
	t.Setenv("HOME", defaultHome)
	t.Setenv("USERPROFILE", defaultHome)
	t.Setenv("PATH", filepath.Join(defaultHome, "bin"))
	t.Setenv("STDIO_TEST_HOME", overrideHome)
	t.Setenv("STDIO_TEST_PATH", overridePath)

	env, err := childEnvironment(map[string]string{
		"HOME": "STDIO_TEST_HOME",
		"PATH": "STDIO_TEST_PATH",
	})
	if err != nil {
		t.Fatal(err)
	}

	got := make(map[string]string, len(env))
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		got[key] = value
	}

	if got["HOME"] != overrideHome || got["PATH"] != overridePath {
		t.Fatalf("explicit overrides = (%q, %q), want (%q, %q)", got["HOME"], got["PATH"], overrideHome, overridePath)
	}
}

func TestChildEnvironmentRejectsMissingExplicitBinding(t *testing.T) {
	if _, err := childEnvironment(map[string]string{"TOKEN": "STDIO_TEST_MISSING"}); err == nil {
		t.Fatal("expected missing explicit environment binding to fail")
	} else if !strings.Contains(err.Error(), `child variable "TOKEN"`) || !strings.Contains(err.Error(), `server variable "STDIO_TEST_MISSING"`) {
		t.Fatalf("missing binding error = %q; want child and server variable names", err)
	}
}
