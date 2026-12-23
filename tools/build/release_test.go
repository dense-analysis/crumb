package main

import (
	"bytes"
	"debug/buildinfo"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
	"github.com/dense-analysis/crumb/internal/version"
)

// TestReleaseTag checks that package versions are unambiguous and safe to use as filenames.
func TestReleaseTag(t *testing.T) {
	for _, tag := range []string{"1.0.0", "0.12.345", "10.20.30"} {
		if !releaseTag.MatchString(tag) {
			t.Errorf("rejected release %q", tag)
		}
	}
	for _, tag := range []string{"", "v1.0.0", "01.0.0", "1.0", "1.0.0-rc1", "../1.0.0", "1.0.0\n"} {
		if releaseTag.MatchString(tag) {
			t.Errorf("accepted invalid release %q", tag)
		}
	}
}

// TestReleasePackages checks the release assets and runs the installed commands through their symlinks.
func TestReleasePackages(t *testing.T) {
	dir := os.Getenv("CRUMB_TEST_RELEASE")
	if dir == "" {
		t.Skip("set CRUMB_TEST_RELEASE to a release directory to check the packages")
	}
	patch, err := os.ReadFile("../../cmd/crumb/testdata/dashboard.diff")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	checkArchive(t, "crumb_"+version.String()+"_source.tar.gz", "tar", "-tzf")
	for arch, rpmArch := range map[string]string{"amd64": "x86_64", "arm64": "aarch64"} {
		for _, system := range []string{"linux", "darwin", "windows"} {
			checkBundle(t, target{system, arch})
		}
		checkArchive(t, "crumb-*."+rpmArch+".rpm", "rpmkeys", "--checksig", "--nosignature")
		deb := checkArchive(t, "crumb_*_"+arch+".deb", "dpkg-deb", "--contents")
		if arch == runtime.GOARCH {
			t.Run(arch, func(t *testing.T) {
				root := t.TempDir()
				if err := run(exec.Command("dpkg-deb", "--extract", deb, root)); err != nil {
					t.Fatal(err)
				}
				checkReview(t, filepath.Join(root, "usr", "bin"), patch)
			})
		}
	}
}

// checkBundle verifies the exact archive layout and both executable targets without running foreign code.
func checkBundle(t *testing.T, platform target) {
	t.Helper()
	name := "crumb_" + version.String() + "_" + platform.os + "_" + platform.arch
	root := t.TempDir()
	suffix := ""
	cmd := exec.Command("tar", "-xzf", name+".tar.gz", "-C", root)
	if platform.os == "windows" {
		suffix = ".exe"
		cmd = exec.Command("unzip", "-q", name+".zip", "-d", root)
	}
	if err := run(cmd); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, name)
	if files, err := filepath.Glob(filepath.Join(dir, "crumb-grammars-*", "*.bin")); err != nil || len(files) == 0 {
		t.Fatalf("missing grammars in %s: %v", name, err)
	}
	for _, command := range []string{"crumb", "crumb-viewer"} {
		info, err := buildinfo.ReadFile(filepath.Join(dir, command+suffix))
		if err != nil {
			t.Fatal(err)
		}
		if info.Path != "github.com/dense-analysis/crumb/cmd/"+command || compiledTarget(info) != platform {
			t.Errorf("%s/%s contains %s built for %v", name, command, info.Path, compiledTarget(info))
		}
	}
}

// compiledTarget returns the platform recorded by Go in a packaged executable.
func compiledTarget(info *buildinfo.BuildInfo) target {
	var platform target
	for _, setting := range info.Settings {
		switch setting.Key {
		case "GOOS":
			platform.os = setting.Value
		case "GOARCH":
			platform.arch = setting.Value
		}
	}
	return platform
}

// checkArchive returns the unique matching file after verifying it with its native tool.
func checkArchive(t *testing.T, pattern, tool string, args ...string) string {
	t.Helper()
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected one %s, found %v (%v)", pattern, matches, err)
	}
	path := matches[0]
	cmd := exec.Command(tool, append(args, path)...)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s: %v", cmd, err)
	}
	return path
}

// checkReview generates a CRUMB diff without a model and renders it outside the installation directory.
func checkReview(t *testing.T, dir string, patch review.Patch) {
	t.Helper()
	t.Chdir(t.TempDir())
	generator := exec.Command(filepath.Join(dir, "crumb"), "-model=", "-no-cache", "-diff", "-")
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
