package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/dense-analysis/crumb/internal/secret"
)

// TestClaudeCode loads the packaged plugin and drives Claude's tool loop through a local Messages endpoint.
func TestClaudeCode(t *testing.T) {
	newWorkspace(t).runClaude(t)
}

// runClaude reviews the staged document and returns the saved path for reuse.
func (w workspace) runClaude(t *testing.T) string {
	t.Helper()
	a := w.newAgent(t, "claude", "mcp__plugin_crumb_crumb__", anthropicResponse)
	a.env = append(a.env,
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"DISABLE_AUTOUPDATER=1",
		"ENABLE_TOOL_SEARCH=false",
		"ANTHROPIC_BASE_URL="+a.url,
		"ANTHROPIC_API_KEY="+secret.New("synthetic").Reveal(),
	)
	a.run(t, "claude", "plugin", "marketplace", "add", a.root)
	a.run(t, "claude", "plugin", "install", "crumb@dense-analysis")
	a.run(t, "claude", "-p",
		"--allowedTools", "mcp__plugin_crumb_crumb", "--model", "claude-sonnet-4-6",
		"--no-session-persistence", "--max-turns", "6", "--tools", "", "--", "/crumb-review staged --web")
	a.check(t)
	return a.saved
}

// anthropicResponse streams one Messages API tool call or a final text response to Claude Code or OpenCode.
func anthropicResponse(w http.ResponseWriter, turn modelTurn) {
	w.Header().Set("Content-Type", "text/event-stream")
	event := func(name string, fields map[string]any) {
		fields["type"] = name
		_, _ = fmt.Fprintf(w, "event: %s\ndata: ", name)
		_ = json.NewEncoder(w).Encode(fields)
		_, _ = fmt.Fprintln(w)
	}
	event("message_start", map[string]any{"message": map[string]any{
		"id": "msg_" + turn.name, "type": "message", "role": "assistant",
		"model": "claude-sonnet-4-6", "content": []any{},
		"usage": map[string]int{"input_tokens": 100, "output_tokens": 1},
	}})
	reason := "end_turn"
	block := map[string]any{"type": "text", "text": ""}
	delta := map[string]any{"type": "text_delta", "text": "Done"}
	if turn.name != "" {
		reason = "tool_use"
		args, _ := json.Marshal(turn.args)
		block = map[string]any{"type": "tool_use", "name": turn.name, "id": "toolu_" + turn.name, "input": map[string]any{}}
		delta = map[string]any{"type": "input_json_delta", "partial_json": string(args)}
	}
	event("content_block_start", map[string]any{"index": 0, "content_block": block})
	event("content_block_delta", map[string]any{"index": 0, "delta": delta})
	event("content_block_stop", map[string]any{"index": 0})
	event("message_delta", map[string]any{
		"delta": map[string]string{"stop_reason": reason}, "usage": map[string]int{"output_tokens": 5},
	})
	event("message_stop", map[string]any{})
}
