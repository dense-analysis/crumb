package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"sync"

	"github.com/dense-analysis/crumb/internal/version"
	"github.com/dense-analysis/crumb/plugins"
)

// CRUMB supports local stdio only, with a fixed set of tools and prompts.
const mcpVersion = "2026-07-28"

var mcpCapabilities = mcpFields{"tools": mcpFields{}, "prompts": mcpFields{}}

// mcpFields holds method-specific result fields before adding protocol metadata.
type mcpFields map[string]any

// mcpInfo advertises the offline icon during discovery without repeating it on each batch.
func mcpInfo(discovery bool) mcpFields {
	info := mcpFields{"name": "crumb", "title": "CRUMB", "version": version.String()}
	if discovery {
		info["icons"] = []mcpFields{{
			"src":      "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(plugins.Icon),
			"mimeType": "image/svg+xml", "sizes": []string{"any"},
		}}
	}
	return info
}

// mcpRequest preserves numeric and string IDs exactly as sent by the host.
type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"` // JSON-RPC version.
	ID      json.RawMessage `json:"id"`      // Absent for notifications.
	Method  string          `json:"method"`  // Operation or notification.
	Params  json.RawMessage `json:"params"`  // Decoded separately to identify invalid parameters.
}

// mcpParams contains the parameters used by the supported methods.
type mcpParams struct {
	Version   string          `json:"protocolVersion"` // Requested handshake version.
	RequestID json.RawMessage `json:"requestId"`       // Request to cancel.
	Name      string          `json:"name"`            // Tool or prompt name.
	Arguments json.RawMessage `json:"arguments"`       // Input for the selected operation.
	Meta      struct {
		Version string `json:"io.modelcontextprotocol/protocolVersion"` // Per-request version.
	} `json:"_meta"` // Modern clients omit the initialization handshake.
}

// mcpResponse carries exactly one of a method result and a protocol error.
type mcpResponse struct {
	JSONRPC string          `json:"jsonrpc"`         // JSON-RPC version.
	ID      json.RawMessage `json:"id"`              // Original ID or null for malformed input.
	Result  mcpFields       `json:"result,omitzero"` // Successful response, including tool errors.
	Error   *mcpError       `json:"error,omitempty"` // Protocol failure.
}

// mcpError reports a protocol problem without echoing host data.
type mcpError struct {
	Code    int       `json:"code"`           // JSON-RPC error code.
	Message string    `json:"message"`        // Human-readable reason.
	Data    mcpFields `json:"data,omitempty"` // Negotiation details for unknown versions.
}

// mcpServer tracks in-flight calls so a host can cancel work while a tool is running.
type mcpServer struct {
	session *pluginSession                // Shared state across calls.
	out     *json.Encoder                 // One JSON object per line.
	stop    context.CancelCauseFunc       // End the session on a failed write.
	mu      sync.Mutex                    // Protects writes and pending calls.
	pending map[string]context.CancelFunc // Cancellation by JSON-RPC ID.
	work    sync.WaitGroup                // Tool calls to drain on disconnect.
}

// serveMCP processes one connection and stops its review and viewer on disconnect.
func serveMCP(ctx context.Context, in io.ReadCloser, out io.Writer) error {
	ctx, stop := context.WithCancelCause(ctx)
	s := mcpServer{
		session: &pluginSession{ctx: ctx}, out: json.NewEncoder(out),
		stop: stop, pending: make(map[string]context.CancelFunc),
	}
	interrupt := context.AfterFunc(ctx, func() { _ = in.Close() })
	lines := bufio.NewScanner(in)
	lines.Buffer(nil, 16<<20)
	for lines.Scan() && ctx.Err() == nil {
		s.receive(lines.Bytes())
	}
	interrupt()
	err := context.Cause(ctx)
	if err == nil {
		err = lines.Err()
	}
	stop(nil)
	s.work.Wait()
	s.session.closeViewer()
	return err
}

// receive handles notifications immediately and keeps stdin responsive during tool calls.
func (s *mcpServer) receive(line []byte) {
	var req mcpRequest
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := json.Unmarshal(line, &req); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			s.send(nil, nil, &mcpError{Code: -32700, Message: "parse error"})
		} else {
			s.send(nil, nil, &mcpError{Code: -32600, Message: "invalid request"})
		}
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" || !validMCPID(req.ID) {
		s.send(nil, nil, &mcpError{Code: -32600, Message: "invalid request"})
		return
	}
	var params mcpParams
	if len(req.Params) > 0 && json.Unmarshal(req.Params, &params) != nil {
		if req.ID != nil {
			s.send(req.ID, nil, &mcpError{Code: -32602, Message: "invalid parameters"})
		}
		return
	}
	s.dispatch(req, params)
}

// validMCPID accepts notifications and JSON string or integer request IDs.
func validMCPID(id json.RawMessage) bool {
	if id == nil || id[0] == '"' {
		return true
	}
	return (id[0] == '-' || id[0] >= '0' && id[0] <= '9') && !bytes.ContainsAny(id, ".eE")
}

// dispatch keeps discovery and cancellation responsive during Git lookups and tool calls.
func (s *mcpServer) dispatch(req mcpRequest, p mcpParams) {
	if req.ID == nil {
		if cancel := s.pending[string(p.RequestID)]; req.Method == "notifications/cancelled" && cancel != nil {
			cancel()
		}
		return
	}
	if _, exists := s.pending[string(req.ID)]; exists {
		s.send(req.ID, nil, &mcpError{Code: -32600, Message: "duplicate request ID"})
		return
	}
	if version := p.Meta.Version; version != "" && version != mcpVersion {
		s.send(req.ID, nil, &mcpError{Code: -32022, Message: "unsupported protocol version",
			Data: mcpFields{"requested": version, "supported": []string{mcpVersion}}})
		return
	}
	switch req.Method {
	case "tools/call":
		s.call(req.ID, p)
		return
	case "prompts/get":
		s.start(req.ID, p, p.prompt)
		return
	}
	result, failure := p.lookup(req.Method)
	s.send(req.ID, p.complete(result), failure)
}

// send writes a single response while the caller holds the server lock.
func (s *mcpServer) send(id json.RawMessage, result mcpFields, failure *mcpError) {
	if err := s.out.Encode(mcpResponse{"2.0", id, result, failure}); err != nil {
		s.stop(err)
	}
}

// complete includes the server identity on per-request protocol responses.
func (p mcpParams) complete(result mcpFields) mcpFields {
	if p.Meta.Version != "" && result != nil {
		result["resultType"] = "complete"
		result["_meta"] = mcpFields{"io.modelcontextprotocol/serverInfo": mcpInfo(p.Name == "")}
	}
	return result
}

// lookup answers discovery requests without touching the current review.
func (p mcpParams) lookup(method string) (mcpFields, *mcpError) {
	switch method {
	case "initialize":
		switch p.Version {
		case "2024-11-05", "2025-03-26", "2025-06-18":
		default:
			p.Version = "2025-11-25"
		}
		return mcpFields{"protocolVersion": p.Version, "capabilities": mcpCapabilities, "serverInfo": mcpInfo(true)}, nil
	case "server/discover":
		return mcpFields{"ttlMs": 0, "cacheScope": "public", "supportedVersions": []string{mcpVersion}, "capabilities": mcpCapabilities}, nil
	case "ping":
		return mcpFields{}, nil
	case "tools/list":
		return mcpFields{"ttlMs": 0, "cacheScope": "public", "tools": pluginTools}, nil
	case "prompts/list":
		prompt := mcpPrompt{"review", reviewDescription, []map[string]string{{"name": "changes"}}}
		return mcpFields{"ttlMs": 0, "cacheScope": "public", "prompts": []mcpPrompt{prompt}}, nil
	}
	return nil, &mcpError{Code: -32601, Message: "method not found"}
}

// mcpPrompt exposes a user action with one optional text argument.
type mcpPrompt struct {
	Name        string              `json:"name"`        // Slash command name.
	Description string              `json:"description"` // Short summary for the command menu.
	Arguments   []map[string]string `json:"arguments"`   // User input accepted by the command.
}

// prompt suggests an exact first call or leaves the original request for the host to interpret.
func (p mcpParams) prompt(ctx context.Context) (mcpFields, *mcpError) {
	if p.Name != "review" {
		return nil, &mcpError{Code: -32602, Message: "unknown prompt"}
	}
	var args struct {
		Changes string `json:"changes"` // Git selection or review path with viewer options.
	}
	if p.Arguments != nil && json.Unmarshal(p.Arguments, &args) != nil {
		return nil, &mcpError{Code: -32602, Message: "invalid prompt arguments"}
	}
	var text string
	if action, ok := matchReview(ctx, args.Changes); ok {
		text = action.prompt()
	} else {
		text = interpretReview(args.Changes)
	}
	message := mcpFields{"role": "user", "content": mcpText(text)}
	return mcpFields{"messages": []mcpFields{message}}, nil
}

// mcpText wraps one text block for a prompt or tool response.
func mcpText(text string) map[string]string {
	return map[string]string{"type": "text", "text": text}
}

// mcpTool binds the public schema and the handler for one operation.
type mcpTool struct {
	Name        string                                                                 `json:"name"`        // Stable tool name.
	Title       string                                                                 `json:"title"`       // Human-readable action for clients.
	Description string                                                                 `json:"description"` // Instructions for the current model.
	InputSchema mcpFields                                                              `json:"inputSchema"` // JSON schema of the input object.
	call        func(*pluginSession, context.Context, json.RawMessage) (string, error) // Typed dispatch.
}

// mcpProperty describes one input field.
type mcpProperty struct {
	Type        string `json:"type"`        // JSON type.
	Description string `json:"description"` // Meaning of the input.
}

// tool decodes arguments into the Go type expected by the bound method.
func tool[T any](name, title, description string, required []string, properties map[string]mcpProperty, run func(*pluginSession, context.Context, T) (string, error)) mcpTool {
	return mcpTool{
		Name: name, Title: title, Description: description,
		InputSchema: mcpFields{"type": "object", "properties": properties, "required": required, "additionalProperties": false},
		call: func(s *pluginSession, ctx context.Context, args json.RawMessage) (string, error) {
			var input T
			dec := json.NewDecoder(bytes.NewReader(args))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&input); err != nil {
				return "", errors.New("invalid arguments for " + name)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if err := ctx.Err(); err != nil {
				return "", err
			}
			return run(s, ctx, input)
		},
	}
}

// call runs a known tool and returns its failure as text the model can correct.
func (s *mcpServer) call(id json.RawMessage, p mcpParams) {
	for _, tool := range pluginTools {
		if tool.Name != p.Name {
			continue
		}
		s.start(id, p, func(ctx context.Context) (mcpFields, *mcpError) {
			text, err := tool.call(s.session, ctx, p.Arguments)
			if err != nil {
				text = err.Error()
			}
			return mcpFields{"content": []map[string]string{mcpText(text)}, "isError": err != nil}, nil
		})
		return
	}
	s.send(id, nil, &mcpError{Code: -32602, Message: "unknown tool"})
}

// start registers a cancellable operation before releasing the connection lock.
func (s *mcpServer) start(id json.RawMessage, p mcpParams, run func(context.Context) (mcpFields, *mcpError)) {
	ctx, cancel := context.WithCancel(s.session.ctx)
	s.pending[string(id)] = cancel
	s.work.Go(func() {
		defer cancel()
		result, failure := run(ctx)
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.pending, string(id))
		if ctx.Err() == nil {
			s.send(id, p.complete(result), failure)
		}
	})
}
