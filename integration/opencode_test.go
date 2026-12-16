package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestOpenCode loads the server plugin in a private OpenCode process and reviews staged changes.
func TestOpenCode(t *testing.T) {
	newWorkspace(t).runOpenCode(t)
}

// runOpenCode reviews the staged document with the headless server plugin.
func (w workspace) runOpenCode(t *testing.T) {
	t.Helper()
	a := w.newAgent(t, "opencode", "crumb_", anthropicResponse)
	a.env = append(a.env, "OPENCODE_DISABLE_MODELS_FETCH=1", "OPENCODE_DISABLE_AUTOUPDATE=1")
	config := fmt.Sprintf(`{
		"plugins": [%q],
		"providers": {
			"local": {
				"name": "Local test",
				"package": "@ai-sdk/anthropic",
				"settings": {"baseURL": %q},
				"models": {"demo": {"name": "Demo", "capabilities": {"tools": true}}}
			}
		}
	}`, filepath.Join(a.root, "plugins", "opencode"), a.url+"/v1")
	if err := os.WriteFile(filepath.Join(a.repo, "opencode.json"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	a.run(t, "opencode", "run", "--standalone", "--model", "local/demo", "--title", "Review", "Generate a CRUMB review of my staged changes and open it in the web viewer.")
	a.check(t)
}
