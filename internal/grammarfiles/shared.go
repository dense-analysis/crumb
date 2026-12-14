//go:build grammar_blobs_external

package grammarfiles

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var (
	directory string // Versioned directory beside the executables, supplied by the release build.
	count     string // Number of grammar blobs shipped for this module version.
)

// Configure confines the shared grammar lookup to the installed bundle regardless of the working directory.
func Configure() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	dir := filepath.Join(filepath.Dir(exe), directory)
	if err := checkDirectory(dir, count); err != nil {
		return err
	}
	return os.Setenv("GOTREESITTER_GRAMMAR_BLOB_DIR", dir)
}

// checkDirectory detects incomplete installations without loading any grammar data at startup.
func checkDirectory(dir, expected string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("shared grammar directory: %w", err)
	}
	n := 0
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), ".bin") {
			n++
		}
	}
	if n == 0 || strconv.Itoa(n) != expected {
		return fmt.Errorf("incomplete grammar files in %s, reinstall the CRUMB bundle", dir)
	}
	return nil
}
