//go:build !linux && (!darwin || !cgo)

package localstate

import (
	"path/filepath"
	"testing"
)

func TestDiscoveryRequiresPrivacyChecks(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	if _, err := Reserve(root, "work"); err == nil {
		t.Fatal("published without OS privacy checks")
	}
	if _, err := Read(root, "work"); err == nil {
		t.Fatal("read without OS privacy checks")
	}
}
