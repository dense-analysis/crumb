package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/dense-analysis/crumb/internal/version"
)

const versionFile = "internal/version/VERSION"

var manifests = []string{
	"plugins/crumb/.codex-plugin/plugin.json",
	"plugins/crumb/.claude-plugin/plugin.json",
	"plugins/opencode/package.json",
}

// manifestVersion matches the top-level version without reformatting the rest of the manifest.
var manifestVersion = regexp.MustCompile(`(?m)^  "version": "[^"]+"`)

// pluginFiles prepares all metadata for one tag before modifying the checkout.
func pluginFiles(root, tag string) (map[string][]byte, error) {
	if !releaseTag.MatchString(tag) {
		return nil, fmt.Errorf("expected a MAJOR.MINOR.PATCH version, got %q", tag)
	}
	files := map[string][]byte{versionFile: []byte(tag + "\n")}
	for _, path := range manifests {
		data, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			return nil, err
		}
		updated := manifestVersion.ReplaceAllLiteral(data, []byte(`  "version": "`+tag+`"`))
		var manifest struct {
			Version string `json:"version"` // Version exposed to the agent.
		}
		if err := json.Unmarshal(updated, &manifest); err != nil || manifest.Version != tag {
			return nil, fmt.Errorf("cannot set version in %s", path)
		}
		files[path] = updated
	}
	script, err := os.ReadFile(filepath.Join(root, "plugins/opencode/launch.sh"))
	if err != nil {
		return nil, err
	}
	config, err := marketplaceConfig(script, tag)
	if err != nil {
		return nil, err
	}
	files["plugins/crumb/.mcp.json"] = config
	return files, nil
}

// marketplaceConfig embeds the launcher because Codex leaves plugin-root placeholders in arguments literal.
func marketplaceConfig(script []byte, tag string) ([]byte, error) {
	// Git supplies a POSIX shell even on Windows and passes the trailing arguments to the function.
	alias := "alias.crumb-plugin=!launch() {\n" + string(script) + "\n}; launch"
	server := map[string]any{
		"command":             "git",
		"args":                []string{"-c", alias, "crumb-plugin", tag, "crumb", "-mcp"},
		"startup_timeout_sec": 150,
		"env_vars":            []string{"HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy", "SSL_CERT_FILE", "CURL_CA_BUNDLE"},
	}
	var output bytes.Buffer
	encoder := json.NewEncoder(&output)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	err := encoder.Encode(map[string]any{"mcpServers": map[string]any{"crumb": server}})
	return output.Bytes(), err
}

// syncPlugins writes the selected version or checks that the tagged checkout already matches it.
func syncPlugins(root, tag string, write bool) error {
	files, err := pluginFiles(root, tag)
	if err != nil {
		return err
	}
	for name, data := range files {
		path := filepath.Join(root, name)
		if write {
			if err := os.WriteFile(path, data, 0644); err != nil {
				return err
			}
			continue
		}
		current, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(current, data) {
			return fmt.Errorf("%s is out of sync with %s, run go run ./tools/build -set-version %s", name, tag, tag)
		}
	}
	return nil
}

// checkRelease prevents publishing commands whose embedded version differs from the plugin release.
func checkRelease(tag string) error {
	if tag != version.String() {
		return fmt.Errorf("release tag %s does not match version %s, run go run ./tools/build -set-version %s", tag, version.String(), tag)
	}
	return syncPlugins(".", tag, false)
}
