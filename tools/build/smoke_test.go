package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// TestBuild runs both installation layouts against the same offline review.
func TestBuild(t *testing.T) {
	if os.Getenv("CRUMB_TEST_BUILD") != "1" {
		t.Skip("set CRUMB_TEST_BUILD=1 to build and run the commands")
	}
	t.Chdir("../..")
	patch, err := os.ReadFile("cmd/crumb/testdata/dashboard.diff")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("standalone", func(t *testing.T) {
		dir := t.TempDir()
		if err := runGo("build", "-trimpath", "-o", dir, "./cmd/..."); err != nil {
			t.Fatal(err)
		}
		checkReview(t, dir, patch)
	})
	t.Run("compact", func(t *testing.T) {
		dir := t.TempDir()
		if err := runGo("run", "./tools/build", "-out", dir); err != nil {
			t.Fatal(err)
		}
		checkReview(t, dir, patch)
	})
}

// checkReview generates a CRUMB diff without a model and renders it outside the installation directory.
func checkReview(t *testing.T, dir string, patch review.Patch) {
	t.Helper()
	t.Chdir(t.TempDir())
	generator := exec.Command(filepath.Join(dir, "crumb"), "-model=", "-diff", "-")
	generator.Stdin = bytes.NewReader(patch)
	generator.Stderr = os.Stderr
	diff, err := generator.Output()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(diff, []byte("# CRUMB 1 ")) {
		t.Fatal("missing CRUMB annotation")
	}

	viewer := exec.Command(filepath.Join(dir, "crumb-viewer"), "-html", "-")
	viewer.Stdin = bytes.NewReader(diff)
	viewer.Stderr = os.Stderr
	page, err := viewer.Output()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(page, []byte("<html")) || !bytes.Contains(page, []byte("ProjectDashboard.tsx")) {
		t.Fatal("missing dashboard review in HTML export")
	}
}
