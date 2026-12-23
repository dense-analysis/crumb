package integration

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dense-analysis/crumb/internal/version"
)

// TestPluginInstall starts each agent without CRUMB on PATH using local release downloads.
func TestPluginInstall(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" || os.Getenv("CRUMB_TEST_AGENTS") != "1" {
		t.Skip("set CRUMB_TEST_AGENTS=1 with the Linux agent fixture and GNU tar")
	}
	name := "crumb_" + version.String() + "_linux_" + runtime.GOARCH
	release := os.Getenv("CRUMB_TEST_RELEASE")
	if release == "" {
		release = localRelease(t, name)
	}
	for _, agent := range []string{"Codex", "ClaudeCode", "OpenCode"} {
		t.Run(agent, func(t *testing.T) {
			w := newWorkspace(t)
			w.agentPath = downloadPath(t, w.home, release)
			switch agent {
			case "Codex":
				w.runCodex(t, "html", " as offline HTML")
			case "ClaudeCode":
				w.runClaude(t)
			case "OpenCode":
				w.runOpenCode(t)
			}
			for _, cmd := range []string{"crumb", "crumb-viewer"} {
				if _, err := os.Stat(filepath.Join(w.home, ".cache", "crumb", "bin", name, cmd)); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// downloadPath replaces curl with a local copy from a temporary release directory.
func downloadPath(t *testing.T, home, release string) string {
	t.Helper()
	bin := t.TempDir()
	// Only the transport is simulated. The plugin must choose the right
	// release, verify it, and unpack both commands and their grammars.
	script := `#!/bin/sh
set -eu
while [ "$1" != -o ]; do shift; done
cp "$HOME/release/${3##*/}" "$2"
`
	if err := os.Symlink(release, filepath.Join(home, "release")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return bin + ":/usr/bin:/bin"
}

// localRelease packages the native CI build when no release directory was requested.
func localRelease(t *testing.T, name string) string {
	t.Helper()
	command, err := exec.LookPath("crumb")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(command)
	grammars, err := filepath.Glob(filepath.Join(dir, "crumb-grammars-*"))
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	archive := name + ".tar.gz"
	path := filepath.Join(out, archive)
	args := []string{"-czf", path, "--transform=s,^," + name + "/,", "-C", dir, "crumb", "crumb-viewer"}
	for _, table := range grammars {
		args = append(args, filepath.Base(table))
	}
	if data, err := exec.Command("tar", args...).CombinedOutput(); err != nil {
		t.Fatalf("packaging native build: %v: %s", err, data)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sums := fmt.Sprintf("%x  %s\n", sha256.Sum256(data), archive)
	root, err := os.OpenRoot(out)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err := root.WriteFile("SHA256SUMS", []byte(sums), 0600); err != nil {
		t.Fatal(err)
	}
	return out
}
