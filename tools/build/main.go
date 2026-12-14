// Command build packages CRUMB with a single shared copy of the bundled grammars.
package main

import (
	"cmp"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	grammarModule = "github.com/odvcencio/gotreesitter"
	grammarConfig = "github.com/dense-analysis/crumb/internal/grammarfiles"
)

// main builds the release commands from the current checkout.
func main() {
	out := flag.String("out", "bin/release", "release directory")
	eval := flag.Bool("eval", false, "also build the native evaluator")
	flag.Parse()
	if err := build(*out, *eval); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// build checks module integrity and links both programs to the same versioned grammar directory.
func build(out string, eval bool) error {
	if err := runGo("mod", "download", grammarModule); err != nil {
		return err
	}
	if err := runGo("mod", "verify"); err != nil {
		return err
	}
	version, root, err := grammarSource()
	if err != nil {
		return err
	}
	name, count, err := copyGrammars(out, version, root)
	if err != nil {
		return err
	}
	if err := copyLicenses(out, root); err != nil {
		return err
	}
	flags := fmt.Sprintf("-s -w -X %s.directory=%s -X %s.count=%d", grammarConfig, name, grammarConfig, count)
	if err := runGo("build", "-trimpath", "-tags", "grammar_blobs_external", "-ldflags", flags,
		"-o", out, "./cmd/crumb", "./cmd/crumb-viewer"); err != nil {
		return err
	}
	if eval {
		return buildEvaluator(out)
	}
	return nil
}

// buildEvaluator enables SIMD on supported targets unless the caller chose compiler experiments.
func buildEvaluator(out string) error {
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", out, "./cmd/crumb-eval")
	arch := cmp.Or(os.Getenv("GOARCH"), runtime.GOARCH)
	if (arch == "amd64" || arch == "arm64") && os.Getenv("GOEXPERIMENT") == "" {
		cmd.Env = append(cmd.Environ(), "GOEXPERIMENT=simd")
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// runGo forwards the toolchain's build output and returns any failure.
func runGo(args ...string) error {
	cmd := exec.Command("go", args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// grammarSource returns the version and root directory of the verified grammar module.
func grammarSource() (string, string, error) {
	cmd := exec.Command("go", "list", "-m", "-f", "{{.Version}}:{{.Dir}}", grammarModule)
	cmd.Stderr = os.Stderr
	output, err := cmd.Output()
	if err != nil {
		return "", "", err
	}
	version, root, ok := strings.Cut(strings.TrimSpace(string(output)), ":")
	if !ok || version == "" || root == "" {
		return "", "", fmt.Errorf("missing grammar module version or directory")
	}
	return version, root, nil
}

// copyLicenses packages the project and HTML viewer licences alongside the grammar notices.
func copyLicenses(out, root string) error {
	for name, source := range map[string]string{
		"LICENSE":                          "LICENSE",
		"LICENSE-HTML":                     filepath.Join("internal", "viewer", "web", "LICENSE"),
		"LICENSE-gotreesitter":             filepath.Join(root, "LICENSE"),
		"THIRD_PARTY_NOTICES-gotreesitter": filepath.Join(root, "THIRD_PARTY_NOTICES"),
	} {
		if err := copyFile(source, filepath.Join(out, name)); err != nil {
			return err
		}
	}
	return nil
}

// copyGrammars installs only the compiled grammar tables from the pinned module.
func copyGrammars(out, version, root string) (string, int, error) {
	source := filepath.Join(root, "grammars", "grammar_blobs")
	entries, err := os.ReadDir(source)
	if err != nil {
		return "", 0, err
	}
	name := "crumb-grammars-" + version
	dir := filepath.Join(out, name)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", 0, err
	}
	n := 0
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".bin") {
			continue
		}
		if err := copyFile(filepath.Join(source, entry.Name()), filepath.Join(dir, entry.Name())); err != nil {
			return "", 0, err
		}
		n++
	}
	if n == 0 {
		return "", 0, fmt.Errorf("no grammar tables found in %s", source)
	}
	return name, n, nil
}

// copyFile publishes a complete file without overwriting the contents of a mapped grammar.
func copyFile(from, to string) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(to), ".crumb-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), to)
}
