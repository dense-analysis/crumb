package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// sourceArchive combines the tagged checkout, vendored Go packages and upstream grammar sources.
func (g grammars) sourceArchive(work, dist, tag string) error {
	name := "crumb_" + tag + "_source"
	archive := filepath.Join(work, "checkout.tar")
	if err := run(exec.Command("git", "archive", "--prefix="+name+"/", "-o", archive,
		"HEAD", "--", ".", ":(exclude).env", ":(exclude)**/.env")); err != nil {
		return err
	}
	if err := run(exec.Command("tar", "-xf", archive, "-C", work)); err != nil {
		return err
	}
	vendor := filepath.Join(work, name, "vendor")
	if err := runGo("mod", "vendor", "-o", vendor); err != nil {
		return err
	}
	if err := dependencyLicenses(vendor, filepath.Join(work, "licenses")); err != nil {
		return err
	}
	if err := g.grammarSources(filepath.Join(work, name, "grammar-sources")); err != nil {
		return err
	}
	return tarball(work, dist, name)
}

// dependencyLicenses preserves the package paths of licence and notice files collected by Go.
func dependencyLicenses(vendor, out string) error {
	if err := os.MkdirAll(out, 0755); err != nil {
		return err
	}
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return err
	}
	license := filepath.Join(strings.TrimSpace(string(root)), "LICENSE")
	if err := copyFile(license, filepath.Join(out, "LICENSE-Go")); err != nil {
		return err
	}
	return fs.WalkDir(os.DirFS(vendor), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		base := strings.ToUpper(entry.Name())
		if !strings.HasPrefix(base, "LICENSE") && !strings.HasPrefix(base, "COPYING") && !strings.Contains(base, "NOTICE") {
			return nil
		}
		dest := filepath.Join(out, path)
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			return err
		}
		return copyFile(filepath.Join(vendor, path), dest)
	})
}

// grammarAudit lists the upstream sources pinned by the verified grammar module.
type grammarAudit struct {
	Entries []struct {
		Name     string // Grammar name used for the source archive.
		Repo     string // Upstream GitHub repository URL.
		Ref      string // Exact commit used to generate the table.
		Copyleft bool   // Whether to include the upstream source.
	} // One record per bundled grammar.
}

// grammarSources includes the original copyleft grammars alongside the vendored generated tables.
func (g grammars) grammarSources(dir string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	manifest := filepath.Join(g.root, "licenses", "grammars.json")
	data, err := os.ReadFile(manifest)
	if err != nil {
		return err
	}
	var audit grammarAudit
	if err := json.Unmarshal(data, &audit); err != nil {
		return err
	}
	if len(audit.Entries) == 0 {
		return fmt.Errorf("empty grammar audit in %s", manifest)
	}
	for _, entry := range audit.Entries {
		if !entry.Copyleft {
			continue
		}
		url := entry.Repo + "/archive/" + entry.Ref + ".tar.gz"
		path := filepath.Join(dir, entry.Name+"-"+entry.Ref+".tar.gz")
		if err := run(exec.Command("curl", "-fsSL", "--proto", "=https", "--retry", "3",
			"--max-time", "120", "-o", path, url)); err != nil {
			return err
		}
		if err := exec.Command("tar", "-tzf", path).Run(); err != nil {
			return fmt.Errorf("invalid grammar source archive from %s: %w", url, err)
		}
	}
	return nil
}
