package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// TestCodexDefault lets the MCP server select the viewer in the current environment.
func TestCodexDefault(t *testing.T) {
	newWorkspace(t).runCodex(t, "", "")
}

// TestCodexHTML checks that an offline review survives the session.
func TestCodexHTML(t *testing.T) {
	newWorkspace(t).runCodex(t, "html", " as offline HTML")
}

// TestCodexWeb exercises the explicit local browser flow through the Codex plugin.
func TestCodexWeb(t *testing.T) {
	newWorkspace(t).runCodex(t, "web", " --web")
}

// runCodex drives the CLI through the review skill with the requested viewing preference.
func (w workspace) runCodex(t *testing.T, mode viewerMode, suffix string) {
	t.Helper()
	a := w.newAgent(t, "codex", "", codexResponse)
	a.mode = mode
	a.changes = "my staged changes"
	prompt := "$crumb:crumb-review " + a.changes + suffix
	home := filepath.Join(a.home, ".codex")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	// Codex's background catalog fetch can outlive the CLI and race TempDir
	// cleanup. Allow local Git only and let the stub reject HTTPS fallbacks.
	a.env = append(a.env, "CODEX_HOME="+home, "GIT_ALLOW_PROTOCOL=file", "HTTPS_PROXY="+a.url)
	a.run(t, "codex", "plugin", "marketplace", "add", a.root)
	a.run(t, "codex", "plugin", "add", "crumb@dense-analysis")
	// Approve only this fixture's plugin tools in the noninteractive session.
	const tools = `plugins={"crumb@dense-analysis"={enabled=true,mcp_servers.crumb.default_tools_approval_mode="approve"}}`
	provider := fmt.Sprintf(`model_providers.stub={name="stub",base_url=%q,wire_api="responses"}`, a.url+"/v1")
	a.run(t, "codex", "exec", "--ephemeral", "--trust", "--sandbox", "workspace-write", "-m", "demo",
		"-c", tools, "-c", `model_provider="stub"`, "-c", provider, prompt)
	a.check(t)
}

// codexResponse streams a namespaced MCP call or the final assistant message.
func codexResponse(w http.ResponseWriter, turn modelTurn) {
	item := map[string]any{
		"id": "msg_done", "type": "message", "role": "assistant",
		"content": []map[string]string{{"type": "output_text", "text": "Done"}},
	}
	if turn.name != "" {
		args, _ := json.Marshal(turn.args)
		item = map[string]any{
			"id": "fc_" + turn.name, "type": "function_call", "call_id": "call_" + turn.name,
			"namespace": "mcp__crumb", "name": turn.name, "arguments": string(args),
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	data, _ := json.Marshal(item)
	_, _ = fmt.Fprintf(w, "data: {\"type\":\"response.output_item.done\",\"item\":%s}\n\n", data)
	_, _ = fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_%s\"}}\n\n", turn.name)
}
