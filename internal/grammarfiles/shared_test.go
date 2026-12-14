//go:build grammar_blobs_external

package grammarfiles

import (
	"os"
	"path/filepath"
	"testing"
)

// TestIncompleteBundle verifies that a missing grammar cannot silently change review output.
func TestIncompleteBundle(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"go.bin", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkDirectory(dir, "2"); err == nil {
		t.Fatal("accepted an incomplete bundle")
	}
	if err := checkDirectory(dir, "1"); err != nil {
		t.Fatal(err)
	}
}
