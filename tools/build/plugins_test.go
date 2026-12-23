package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/version"
)

// TestPluginVersions checks the committed metadata and rejects an unrelated release tag.
func TestPluginVersions(t *testing.T) {
	t.Chdir("../..")
	if err := checkRelease(version.String()); err != nil {
		t.Fatal(err)
	}
	if err := checkRelease(version.String() + "1"); err == nil {
		t.Fatal("accepted a tag with a different version")
	}
}

// TestSetVersion updates all three manifests, the commands and the launcher together.
func TestSetVersion(t *testing.T) {
	root := t.TempDir()
	for _, name := range append([]string{"plugins/opencode/launch.sh", versionFile}, manifests...) {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := copyFile(filepath.Join("../..", name), path); err != nil {
			t.Fatal(err)
		}
	}
	const tag = "42.0.9"
	if err := syncPlugins(root, tag, true); err != nil {
		t.Fatal(err)
	}
	if err := syncPlugins(root, tag, false); err != nil {
		t.Fatal(err)
	}
	for _, name := range append([]string{"plugins/crumb/.mcp.json", versionFile}, manifests...) {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || !strings.Contains(string(data), tag) {
			t.Errorf("%s missing %s: %v", name, tag, err)
		}
	}
	if err := syncPlugins(root, "v1.0.0", true); err == nil {
		t.Fatal("accepted an invalid plugin version")
	}
}

// TestPluginDownload runs the installed MCP command against local archives for all six targets.
func TestPluginDownload(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("simulates uname and POSIX command paths on Linux")
	}
	for system, uname := range map[string]string{"linux": "Linux", "darwin": "Darwin", "windows": "MINGW64_NT-10.0"} {
		for arch, machine := range map[string]string{"amd64": "x86_64", "arm64": "aarch64"} {
			t.Run(system+"/"+arch, func(t *testing.T) {
				testDownload(t, target{system, arch}, uname, machine)
			})
		}
	}
}

// testDownload checks exact URLs, checksum rejection, safe installation and offline reuse.
func testDownload(t *testing.T, platform target, uname, machine string) {
	t.Helper()
	home := filepath.Join(t.TempDir(), "user home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	tag := version.String()
	name := fmt.Sprintf("crumb_%s_%s_%s", tag, platform.os, platform.arch)
	archive := fakeBundle(t, home, name, platform.os)
	writeStub(t, home, "uname", fmt.Sprintf("case $1 in -s) echo %s;; -m) echo %s;; esac", uname, machine))
	writeStub(t, home, "curl", `while [ "$1" != -o ]; do shift; done
case "$3" in
  https://github.com/dense-analysis/crumb/releases/download/`+tag+`/*) cp "$HOME/${3##*/}" "$2";;
  *) exit 1;;
esac`)
	// A mismatched pair on PATH must not be used.
	writeStub(t, home, "crumb", "echo 0.0.1")
	writeStub(t, home, "crumb-viewer", "echo 0.0.1")
	writeSums(t, home, archive, nil)
	if out, err := launchPlugin(t, home); err == nil || !strings.Contains(out, "SHA256SUMS mismatch") {
		t.Fatalf("expected checksum failure: %s (%v)", out, err)
	}
	data, err := os.ReadFile(filepath.Join(home, archive))
	if err != nil {
		t.Fatal(err)
	}
	writeSums(t, home, archive, data)
	checkLaunch(t, home)
	writeStub(t, home, "curl", "exit 1")
	checkLaunch(t, home)
}

// writeStub installs a synthetic executable in the test's private PATH.
func writeStub(t *testing.T, dir, name, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nset -eu\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
}

// fakeBundle uses the release packagers to archive a pair of executable stand-ins.
func fakeBundle(t *testing.T, home, name, system string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, name)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	suffix := ""
	if system == "windows" {
		suffix = ".exe"
	}
	writeStub(t, dir, "crumb"+suffix, `if [ "$1" = -version ]; then echo `+version.String()+`; exit; fi
[ "$1" = -mcp ] && exec crumb-viewer`+suffix+` "$1"`)
	writeStub(t, dir, "crumb-viewer"+suffix, `if [ "$1" = -version ]; then echo `+version.String()+`; exit; fi
echo "viewer $1"`)
	if system == "windows" {
		if err := zipBundle(root, filepath.Join(home, name+".zip")); err != nil {
			t.Fatal(err)
		}
		return name + ".zip"
	}
	if err := tarball(root, home, name); err != nil {
		t.Fatal(err)
	}
	return name + ".tar.gz"
}

// writeSums emits a release checksum list with an unrelated entry first.
func writeSums(t *testing.T, home, archive string, data []byte) {
	t.Helper()
	sums := fmt.Sprintf("%x  other\n%x  %s\n", sha256.Sum256(nil), sha256.Sum256(data), archive)
	dir, err := os.OpenRoot(home)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dir.Close() }()
	if err := dir.WriteFile("SHA256SUMS", []byte(sums), 0600); err != nil {
		t.Fatal(err)
	}
}

// launchPlugin starts exactly the command the marketplaces install in an isolated environment.
func launchPlugin(t *testing.T, home string) (string, error) {
	t.Helper()
	var config struct {
		Servers map[string]struct {
			Command string   `json:"command"` // Launcher executable.
			Args    []string `json:"args"`    // Arguments supplied by the host.
		} `json:"mcpServers"` // Installed server commands.
	}
	data, err := os.ReadFile("../../plugins/crumb/.mcp.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	server := config.Servers["crumb"]
	cmd := exec.Command(server.Command, server.Args...)
	cmd.Env = []string{"HOME=" + home, "PATH=" + home + ":/usr/bin:/bin"}
	cmd.Dir = home
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// checkLaunch verifies that only the expected server output reaches the host.
func checkLaunch(t *testing.T, home string) {
	t.Helper()
	if out, err := launchPlugin(t, home); err != nil || out != "viewer -mcp\n" {
		t.Fatalf("unexpected plugin output %q: %v", out, err)
	}
}
