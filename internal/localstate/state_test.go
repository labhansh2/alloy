package localstate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNamesAndPrivateBindings(t *testing.T) {
	for _, name := range []string{"../outside", "", ".", "a/b", "a b", "list", "Shakudō"} {
		if ValidateName(name) == nil {
			t.Errorf("accepted %q", name)
		}
	}

	root := filepath.Join(t.TempDir(), ".alloy")

	dir := filepath.Join(root, "teralith")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}

	want := Binding{URL: "http://127.0.0.1:1234", ControlURL: "http://127.0.0.1:1235", Token: strings.Repeat("s", 48)}

	path := filepath.Join(dir, "runtime.json")
	if err := WriteJSON(path, want); err != nil {
		t.Fatal(err)
	}

	got, err := Read(root, "teralith")
	if err != nil || got != want {
		t.Fatalf("binding = %v, %v", got.URL, err)
	}

	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}

	if _, err := Read(root, "teralith"); err == nil {
		t.Fatal("accepted public credential file")
	}

	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}

	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}

	if _, err := Read(root, "teralith"); err == nil {
		t.Fatal("accepted public Alloy root")
	}

	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}

	link := filepath.Join(root, "alias")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}

	if _, err := Read(root, "alias"); err == nil {
		t.Fatal("accepted server symlink")
	}
}
