package main

import (
	"archive/zip"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
)

const nfpm = "github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.2"

var releaseTag = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// target selects the Go platform for a portable bundle and its native packages.
type target struct {
	os   string // GOOS, or empty to use the caller's environment.
	arch string // GOARCH, also used by nFPM to select the package architecture.
}

// release stages a complete set of assets in isolation before publishing the directory.
func (g grammars) release(out, tag string) error {
	if _, err := os.Lstat(out); err == nil {
		return fmt.Errorf("release directory %s already exists, choose a new -out directory", out)
	} else if !os.IsNotExist(err) {
		return err
	}
	parent := filepath.Dir(out)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	work, err := os.MkdirTemp(parent, ".crumb-release-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	dist := filepath.Join(work, "dist")
	if err := os.Mkdir(dist, 0755); err != nil {
		return err
	}
	if err := g.sourceArchive(work, dist, tag); err != nil {
		return err
	}
	for _, system := range []string{"linux", "darwin", "windows"} {
		for _, arch := range []string{"amd64", "arm64"} {
			if err := g.bundle(work, dist, tag, target{system, arch}); err != nil {
				return err
			}
		}
	}
	return os.Rename(dist, out)
}

// bundle packages the same compact installation in each format for one platform.
func (g grammars) bundle(work, dist, tag string, platform target) error {
	name := fmt.Sprintf("crumb_%s_%s_%s", tag, platform.os, platform.arch)
	parent := filepath.Join(work, platform.os, platform.arch)
	dir := filepath.Join(parent, name)
	if err := g.compact(dir, platform); err != nil {
		return err
	}
	if err := os.CopyFS(filepath.Join(dir, "licenses"), os.DirFS(filepath.Join(work, "licenses"))); err != nil {
		return err
	}
	if platform.os == "windows" {
		return zipBundle(parent, filepath.Join(dist, name+".zip"))
	}
	if err := tarball(parent, dist, name); err != nil {
		return err
	}
	if platform.os == "linux" {
		return linuxPackages(dir, dist, tag, platform.arch)
	}
	return nil
}

// linuxPackages lets nFPM choose the conventional filename and architecture for each distribution.
func linuxPackages(dir, dist, tag, arch string) error {
	for _, format := range []string{"deb", "rpm"} {
		cmd := exec.Command("go", "run", nfpm, "package", "-f", "tools/build/nfpm.yaml", "-p", format, "-t", dist)
		cmd.Env = append(cmd.Environ(), "CRUMB_BUNDLE="+dir, "CRUMB_VERSION="+tag, "CRUMB_ARCH="+arch)
		if err := run(cmd); err != nil {
			return err
		}
	}
	return nil
}

// tarball archives a single top-level directory with the binaries' executable permissions.
func tarball(parent, dist, name string) error {
	return run(exec.Command("tar", "-czf", filepath.Join(dist, name+".tar.gz"), "-C", parent, name))
}

// zipBundle archives the Windows installation under its versioned directory.
func zipBundle(parent, path string) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	archive := zip.NewWriter(file)
	return errors.Join(archive.AddFS(os.DirFS(parent)), archive.Close(), file.Close())
}
