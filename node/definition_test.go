package node

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadDefinition(t *testing.T) {
	for _, tc := range []struct {
		name, contents string
		valid          bool
	}{
		{"minimal", "name: notes-worker\n", true},
		{"comments", "# ordinary project metadata\nname: 'notes-worker'\n", true},
		{"unknown-field", "name: notes-worker\nrun: echo hello\n", false},
		{"duplicate", "name: first\nname: second\n", false},
		{"multiple-documents", "name: first\n---\nname: second\n", false},
		{"empty-second-document", "name: first\n---\n", false},
		{"empty", "", false},
		{"missing-name", "{}\n", false},
		{"number", "name: 42\n", false},
		{"boolean", "name: true\n", false},
		{"null", "name: null\n", false},
		{"invalid-name", "name: bad name\n", false},
		{"invalid-yaml", "name: [\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "node.yaml")
			if err := os.WriteFile(path, []byte(tc.contents), 0644); err != nil {
				t.Fatal(err)
			}

			definition, err := LoadDefinition(path)
			if tc.valid && (err != nil || definition.Name != "notes-worker") {
				t.Fatalf("definition = %+v, %v", definition, err)
			}

			if !tc.valid && err == nil {
				t.Fatal("accepted invalid definition")
			}
		})
	}
}

func TestDefinitionBoundsAndFileTypes(t *testing.T) {
	dir := t.TempDir()

	path := filepath.Join(dir, "node.yaml")
	if _, err := LoadDefinition(path); !os.IsNotExist(err) {
		t.Fatal("missing definition error was lost")
	}

	if err := os.WriteFile(path, []byte("name: "+strings.Repeat("x", 17<<10)), 0644); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadDefinition(path); err == nil {
		t.Fatal("accepted oversized definition")
	}

	link := filepath.Join(dir, "alias.yaml")
	if err := os.Symlink(path, link); err != nil {
		t.Skip(err)
	}

	if _, err := LoadDefinition(link); err == nil {
		t.Fatal("accepted symlink definition")
	}

	if _, err := LoadDefinition(dir); err == nil {
		t.Fatal("accepted directory definition")
	}
}
