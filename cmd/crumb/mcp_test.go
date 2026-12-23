package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/dense-analysis/crumb/internal/version"
)

// agentClient sends real stdio frames without sharing the server's wire types.
type agentClient struct {
	in  *json.Encoder // Requests and notifications.
	out *json.Decoder // One response per request.
	id  int           // Next request number.
}

// pluginClient connects a credential-free host to an in-process server.
func pluginClient(t *testing.T) *agentClient {
	t.Helper()
	host, server := net.Pipe()
	if err := host.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		defer func() { _ = server.Close() }()
		done <- serveMCP(context.Background(), server, server)
	}()
	t.Cleanup(func() {
		_ = host.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return connectPlugin(t, host, host)
}

// startPlugin starts both ends of the CLI transport and checks for a clean exit.
func startPlugin(t *testing.T) *agentClient {
	t.Helper()
	cmd := exec.Command("crumb", "-mcp")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	})
	return connectPlugin(t, in, out)
}

// connectPlugin performs the handshake and sends a notification requiring no reply.
func connectPlugin(t *testing.T, in io.Writer, out io.Reader) *agentClient {
	t.Helper()
	c := &agentClient{in: json.NewEncoder(in), out: json.NewDecoder(out)}
	var result struct {
		Version string `json:"protocolVersion"` // Negotiated version.
		Server  struct {
			Version string `json:"version"` // CRUMB release version.
		} `json:"serverInfo"` // Server metadata presented to the agent.
	}
	c.request(t, "initialize", map[string]any{
		"protocolVersion": "2025-11-25", "clientInfo": map[string]string{"name": "test", "version": "1"}, "capabilities": struct{}{},
	}, &result)
	if result.Version != "2025-11-25" {
		t.Fatalf("unexpected protocol version %q", result.Version)
	}
	if result.Server.Version != version.String() {
		t.Fatalf("unexpected CRUMB release %q", result.Server.Version)
	}
	if err := c.in.Encode(map[string]string{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
		t.Fatal(err)
	}
	return c
}

// request checks the envelope and decodes a successful response.
func (c *agentClient) request(t *testing.T, method string, params any, result any) {
	t.Helper()
	c.id++
	if err := c.in.Encode(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params}); err != nil {
		t.Fatal(err)
	}
	var response struct {
		ID     int             `json:"id"`     // Request number.
		Result json.RawMessage `json:"result"` // Operation-specific data.
		Error  json.RawMessage `json:"error"`  // Protocol failure.
	}
	if err := c.out.Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.ID != c.id || response.Error != nil {
		t.Fatalf("unexpected %s reply %d: %s", method, response.ID, response.Error)
	}
	if err := json.Unmarshal(response.Result, result); err != nil {
		t.Fatal(err)
	}
}

// pluginCall returns one text result after checking the expected success or failure.
func pluginCall(t *testing.T, c *agentClient, name string, args any, wantError bool) string {
	t.Helper()
	var result struct {
		IsError bool                `json:"isError"` // Tool execution failed.
		Content []map[string]string `json:"content"` // Model-visible blocks.
	}
	c.request(t, "tools/call", map[string]any{"name": name, "arguments": args}, &result)
	if result.IsError != wantError || len(result.Content) != 1 || result.Content[0]["type"] != "text" {
		t.Fatalf("unexpected %s result: %+v", name, result)
	}
	return result.Content[0]["text"]
}

// TestMCPFrames checks error recovery, notification silence and exact request IDs.
func TestMCPFrames(t *testing.T) {
	const input = `{
{"jsonrpc":"2.0","id":false,"method":"ping"}
{"jsonrpc":"2.0","method":"tools/call","params":{"name":"generate"}}
{"jsonrpc":"2.0","id":"x","method":"bogus"}
{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"bogus"}}
{"jsonrpc":"2.0","id":2,"method":"ping","params":[]}
{"jsonrpc":"2.0","id":3,"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"future"}}}
{"jsonrpc":"2.0","id":9007199254740993,"method":"ping"}
`
	var out strings.Builder
	if err := serveMCP(t.Context(), io.NopCloser(strings.NewReader(input)), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := []string{`"code":-32700`, `"code":-32600`, `"id":"x","error":{"code":-32601`, `"code":-32602`, `"code":-32602`, `"code":-32022`, `"id":9007199254740993,"result":{}`}
	if len(lines) != len(want) {
		t.Fatalf("unexpected replies: %s", out.String())
	}
	for i, match := range want {
		if !strings.Contains(lines[i], match) {
			t.Errorf("reply %d: %s", i, lines[i])
		}
	}
}

// TestMCPDiscovery checks both tool discovery and prompt invocation without an LLM.
func TestMCPDiscovery(t *testing.T) {
	c := pluginClient(t)
	params := map[string]any{"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": "2026-07-28", "io.modelcontextprotocol/clientCapabilities": struct{}{}}}
	var info struct {
		Versions []string `json:"supportedVersions"` // Supported discovery versions.
		Scope    string   `json:"cacheScope"`        // Required discovery cache scope.
	}
	c.request(t, "server/discover", params, &info)
	if len(info.Versions) != 1 || info.Versions[0] != "2026-07-28" || info.Scope != "public" {
		t.Fatalf("bad discovery response: %+v", info)
	}
	var list struct {
		Tools   []mcpTool   `json:"tools"`   // Published callable tools.
		Prompts []mcpPrompt `json:"prompts"` // User-facing commands.
	}
	c.request(t, "tools/list", params, &list)
	c.request(t, "prompts/list", params, &list)
	if len(list.Tools) != 3 || len(list.Prompts) != 1 || list.Prompts[0].Name != "review" {
		t.Fatalf("bad catalog: %+v", list)
	}
	var prompt struct {
		Messages []struct {
			Content map[string]string `json:"content"` // Instruction block.
		} `json:"messages"` // Host messages.
	}
	c.request(t, "prompts/get", map[string]any{"name": "review", "arguments": map[string]string{"changes": "staged\nweb"}}, &prompt)
	if len(prompt.Messages) != 1 || !strings.HasSuffix(prompt.Messages[0].Content["text"], `changes = "staged\nweb"`) {
		t.Fatalf("bad prompt: %+v", prompt)
	}
	pluginCall(t, c, "generate", map[string]any{"source": "staged", "bogus": true}, true)
}

// TestMCPPresentation checks offline branding and action labels without repeating SVG data in tool results.
func TestMCPPresentation(t *testing.T) {
	c := pluginClient(t)
	params := map[string]any{"_meta": map[string]string{"io.modelcontextprotocol/protocolVersion": mcpVersion}}
	var catalog struct {
		Tools []mcpTool `json:"tools"` // Actions available in the host.
		Meta  struct {
			Info struct {
				Title string `json:"title"` // Server display name.
				Icons []struct {
					Src string `json:"src"` // Embedded image URL.
				} `json:"icons"` // Artwork available without networking.
			} `json:"io.modelcontextprotocol/serverInfo"` // Client-facing identity.
		} `json:"_meta"` // Discovery metadata.
	}
	c.request(t, "tools/list", params, &catalog)
	info := catalog.Meta.Info
	if info.Title != "CRUMB" || len(info.Icons) != 1 || !strings.HasPrefix(info.Icons[0].Src, "data:image/svg+xml;base64,") {
		t.Fatal("missing CRUMB title or offline icon")
	}
	for _, tool := range catalog.Tools {
		if tool.Title == "" {
			t.Errorf("missing action title for %s", tool.Name)
		}
	}
	params["name"] = "view"
	params["arguments"] = viewInput{Path: "invalid"}
	var result json.RawMessage
	c.request(t, "tools/call", params, &result)
	if strings.Contains(string(result), "data:image/") {
		t.Error("tool call repeated the discovery icon")
	}
}

// TestMCPCancel ensures an interrupted tool never runs or sends a late reply.
func TestMCPCancel(t *testing.T) {
	var out strings.Builder
	ctx, stop := context.WithCancelCause(t.Context())
	defer stop(nil)
	s := mcpServer{
		session: &pluginSession{ctx: ctx}, out: json.NewEncoder(&out),
		stop: stop, pending: make(map[string]context.CancelFunc),
	}
	// Hold the review lock so the tool stays pending until cancellation.
	s.session.mu.Lock()
	s.receive([]byte(`{"jsonrpc":"2.0","id":"tool","method":"tools/call","params":{"name":"view","arguments":{"path":"invalid"}}}`))
	s.receive([]byte(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"tool"}}`))
	s.receive([]byte(`{"jsonrpc":"2.0","id":4,"method":"ping"}`))
	s.session.mu.Unlock()
	s.work.Wait()
	if len(s.pending) != 0 || strings.TrimSpace(out.String()) != `{"jsonrpc":"2.0","id":4,"result":{}}` {
		t.Fatalf("unexpected replies after cancellation: %s", out.String())
	}
}
