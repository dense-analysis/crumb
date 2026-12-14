package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/dense-analysis/crumb/internal/usage"
)

// callLog serializes trace writes from all workers.
// One JSON line per transport attempt. No credentials, endpoint URLs,
// provider error bodies or opaque reasoning items belong in the log.
type callLog struct {
	mu       sync.Mutex // Protects the file and the first write error.
	file     *os.File   // Private JSON Lines destination for this review.
	contents bool       // Whether to include sanitized request and output bodies.
	err      error      // First write or encoding failure, reported on close.
}

// openCallLog creates a private trace file and refuses to overwrite an existing path.
func openCallLog(path string, contents bool) (*callLog, error) {
	if isDotenv(path) {
		return nil, errors.New("refusing to use .env as a log")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, fmt.Errorf("create new LLM log: %w", err)
	}
	return &callLog{file: f, contents: contents}, nil
}

// close closes the trace file and reports any earlier write failure.
func (l *callLog) close() error {
	if err := errors.Join(l.err, l.file.Close()); err != nil {
		return fmt.Errorf("write LLM log: %w", err)
	}
	return nil
}

// callRecord captures the timing and usage of one transport attempt.
type callRecord struct {
	Started      time.Time       `json:"started_at"`             // UTC time when the attempt began.
	Duration     float64         `json:"elapsed_ms"`             // Elapsed milliseconds for the attempt.
	Model        string          `json:"model"`                  // Requested model ID.
	Effort       string          `json:"effort"`                 // Requested reasoning level.
	Transport    string          `json:"transport"`              // API and protocol used for this attempt.
	Worker       int             `json:"worker"`                 // One-based worker number.
	Batch        int             `json:"batch"`                  // One-based batch number within the worker.
	Turn         int             `json:"turn"`                   // One-based conversation turn within the batch.
	Parts        int             `json:"parts"`                  // Number of diff parts or step files in the request.
	Steps        int             `json:"steps,omitempty"`        // Number of planned operations sent for review.
	Rows         int             `json:"rows"`                   // Number of source or diff rows submitted.
	Incremental  bool            `json:"incremental"`            // Whether the request continues a previous response by ID.
	Status       string          `json:"status"`                 // Outcome category for the attempt.
	KeySource    string          `json:"key_source,omitempty"`   // Credential origin for authentication failures.
	HTTPStatus   int             `json:"http_status,omitempty"`  // HTTP status when available, including socket upgrades.
	RequestBytes int             `json:"request_bytes"`          // Size of the serialized request before redaction.
	OutputBytes  int             `json:"output_bytes"`           // Size of the serialized model output before redaction.
	Prefix       string          `json:"prefix_sha256"`          // SHA-256 of the shared model settings, tools and guidance.
	CacheMode    string          `json:"cache_mode,omitempty"`   // Requested prompt caching policy.
	Tools        []string        `json:"tools_called,omitempty"` // Tool names requested by the model in reply order.
	Usage        usage.Totals    `json:"usage"`                  // Token accounting for this attempt alone.
	Request      json.RawMessage `json:"request,omitempty"`      // Optional sanitized request body.
	Output       json.RawMessage `json:"output,omitempty"`       // Optional sanitized model reply.
}

// beginCall resets attempt accounting and starts a trace record when logging is enabled.
func (c *modelClient) beginCall(transport string, req any, incremental bool) *callRecord {
	c.status = 0
	c.turnUsage = usage.Totals{}
	if c.log == nil {
		return nil
	}
	raw, _ := json.Marshal(req)
	r := &callRecord{
		Started: time.Now().UTC(), Model: c.model, Effort: c.reasoningEffort, Transport: transport,
		Worker: c.worker + 1, Batch: c.batch, Turn: c.turn, Parts: c.parts, Rows: c.rows, Steps: c.steps,
		Incremental: incremental, RequestBytes: len(raw), Prefix: c.prefix,
	}
	switch q := req.(type) {
	case responseRequest:
		r.CacheMode = q.CacheOptions["mode"]
	case socketCreate:
		r.CacheMode = q.CacheOptions["mode"]
	}
	if c.log.contents {
		r.Request = safeContent(raw, c.bearerToken())
	}
	return r
}

// recordUsage adds the provider's token counts to the current attempt and review totals.
func (c *modelClient) recordUsage(raw json.RawMessage) {
	c.turnUsage.Record(raw)
	c.usage.Add(c.turnUsage)
}

// safeContent removes echoed credentials and opaque reasoning from JSON before logging.
func safeContent(data []byte, key SecretString) json.RawMessage {
	if len(data) == 0 {
		return nil
	}
	var v any
	if json.Unmarshal(data, &v) != nil {
		return nil
	}
	raw, _ := json.Marshal(sanitizeTrace(v, key))
	return raw
}

// sanitizeTrace strips opaque reasoning and redacts the credential in JSON strings and object keys.
func sanitizeTrace(item any, key SecretString) any {
	switch val := item.(type) {
	case string:
		return key.Redact(val)
	case []any:
		for i, child := range val {
			val[i] = sanitizeTrace(child, key)
		}
	case map[string]any:
		if val["type"] == "reasoning" {
			return map[string]any{"type": "reasoning"}
		}
		delete(val, "encrypted_content")
		for name, child := range val {
			if key.Redact(name) != name {
				delete(val, name)
				continue
			}
			val[name] = sanitizeTrace(child, key)
		}
	}
	return item
}

// finishCall records the outcome and appends a sanitized trace entry when enabled.
func (c *modelClient) finishCall(r *callRecord, out any, err error) {
	if r == nil {
		return
	}
	r.Duration = float64(time.Since(r.Started)) / float64(time.Millisecond)
	r.Status = "ok"
	r.HTTPStatus = c.status
	r.Usage = c.turnUsage
	if err != nil {
		r.Status = "error"
		if _, ok := errors.AsType[*credentialError](err); ok {
			r.Status = "authentication"
			r.KeySource = c.keySource.Label()
		}
	} else {
		raw, _ := json.Marshal(out)
		r.OutputBytes = len(raw)
		if c.log.contents {
			r.Output = safeContent(raw, c.bearerToken())
		}
		r.recordTools(out)
	}
	c.log.appendRecord(r)
}

// recordTools records recognized tool names without exposing their arguments.
func (r *callRecord) recordTools(out any) {
	switch result := out.(type) {
	case message:
		for _, call := range result.ToolCalls {
			r.recordTool(call.Function.Name)
		}
		var action agentAction
		if json.Unmarshal([]byte(result.Content), &action) == nil && action.Tool != "" {
			r.recordTool(action.Tool)
		}
	case []json.RawMessage:
		for _, v := range result {
			var item responseItem
			if json.Unmarshal(v, &item) == nil && item.Type == "function_call" {
				r.recordTool(item.Name)
			}
		}
	}
}

// appendRecord serializes writes across workers and retains the first log error.
func (l *callLog) appendRecord(r *callRecord) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return
	}
	line, marshalErr := json.Marshal(r)
	if marshalErr != nil {
		l.err = marshalErr
		return
	}
	_, l.err = l.file.Write(append(line, '\n'))
}

// setPrefix records a digest of the shared model settings, tools and guidance for tracing.
func (c *modelClient) setPrefix(instructions string, tools []json.RawMessage) {
	if c.log == nil {
		return
	}
	raw, _ := json.Marshal([]any{c.model, c.reasoningEffort, tools, instructions})
	c.prefix = fmt.Sprintf("%x", sha256.Sum256(raw))
}

// recordTool retains recognized tool names and hides arbitrary provider-supplied names.
func (r *callRecord) recordTool(name string) {
	switch name {
	case "read_context", "inspect_diff", "check_coverage":
	default:
		name = "unknown"
	}
	r.Tools = append(r.Tools, name)
}
