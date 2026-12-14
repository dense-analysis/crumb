package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// TestMultiplexedFilesReceiveOwnReplies checks that concurrent workers receive the replies for
// their own files.
func TestMultiplexedFilesReceiveOwnReplies(t *testing.T) {
	var connections atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connections.Add(1)
		serveSocket(t, w, r, replyInReverse)
	}))
	defer server.Close()
	client := testClient(t, server.URL+"/responses", "example")
	client.jobs = 2
	client.useWebSocket = true
	patch := addedSource("first.md", strings.Repeat("a", 8000)) + addedSource("second.md", strings.Repeat("b", 8000))
	files, err := review.ParseDiff([]byte(patch))
	if err != nil {
		t.Fatal(err)
	}
	if notice, err := summarize(t.Context(), client, files); err != nil || notice != "" {
		t.Fatalf("multiplex: %v %s", err, notice)
	}
	if connections.Load() != 1 || client.usage.Turns != 2 || client.usage.Input != 22 {
		t.Fatalf("bad connection or usage count: %+v", client.usage)
	}
	for _, f := range files {
		if f.Hunks[0].Blocks[0].Brief != f.Path() {
			t.Fatal("crossed worker responses")
		}
	}
}

// replyInReverse answers the second worker first to expose any mix-up in stream routing.
func replyInReverse(s testSocket) {
	first, ok := s.read()
	if !ok {
		return
	}
	second, ok := s.read()
	if !ok {
		return
	}
	if first.Stream == "" || second.Stream == "" || first.Stream == second.Stream {
		s.t.Error("overlapping workers shared a stream")
	}
	replyWithPath(s, second)
	replyWithPath(s, first)
}

// replyWithPath uses the requested file path as the preview for this stream.
func replyWithPath(s testSocket, req socketRequest) {
	var input message
	var parts []part
	if len(req.Input) == 0 || json.Unmarshal(req.Input[0], &input) != nil ||
		json.Unmarshal([]byte(input.Content), &parts) != nil || len(parts) != 1 {
		s.t.Error("unexpected request")
		return
	}
	item := textItem(fmt.Sprintf(`{"1":%q}`, parts[0].Path))
	s.send(map[string]any{
		"type":      "response.completed",
		"stream_id": req.Stream,
		"response": map[string]any{
			"id":     req.Stream,
			"output": []any{item},
			"usage":  map[string]int{"input_tokens": 11, "output_tokens": 3},
		},
	})
}

// TestStableDeveloperPrefixAndSocketRecovery checks that reconnecting preserves the shared
// developer guidance.
func TestStableDeveloperPrefixAndSocketRecovery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveSocket(t, w, r, replayAfterLostResponse)
	}))
	defer server.Close()
	client := testClient(t, server.URL+"/responses?token=private-endpoint", "gpt-6.2-sol")
	client.apiKey = newSecretString("private-key")
	client.official, client.useWebSocket = true, true
	defer client.socket.close()
	name := filepath.Join(t.TempDir(), "trace.jsonl")
	log, err := openCallLog(name, true)
	if err != nil {
		t.Fatal(err)
	}
	client.log = log
	if _, err := client.complete(t.Context(), testResponsesPart()); err != nil {
		t.Fatal(err)
	}
	if err := client.log.close(); err != nil {
		t.Fatal(err)
	}
	records := readRecoveryLog(t, name)
	checkRecoveryTrace(t, records, client.usage.Turns)
}

// replayAfterLostResponse checks ordered tool results and forces a full history replay.
func replayAfterLostResponse(s testSocket) {
	first, ok := s.read()
	if !ok || !hasCachedPrefix(first) {
		s.t.Error("missing stable developer prompt")
		return
	}
	reasoning := map[string]string{"type": "reasoning", "encrypted_content": "opaque-secret"}
	if !s.complete("one", reasoning, inspectItem("a"), inspectItem("b")) {
		return
	}

	delta, ok := s.read()
	if !ok || !orderedToolResults(delta) {
		s.t.Error("tool replies must preserve call order")
		return
	}
	if !s.send(map[string]any{
		"type":   "error",
		"status": 400,
		"error":  map[string]string{"code": "previous_response_not_found"},
	}) {
		return
	}

	full, ok := s.read()
	if !ok || !replayedHistory(first, delta, full) {
		s.t.Error("lost ordered history during socket recovery")
		return
	}
	s.complete("two", testResponsesProposal())
}

// hasCachedPrefix checks the stable developer message and cache policy.
func hasCachedPrefix(first socketRequest) bool {
	if first.Instructions != "" || len(first.Input) != 2 || first.CacheOptions["mode"] != "implicit" {
		return false
	}
	prefix := string(first.Input[0])
	return strings.Contains(prefix, `"role":"developer"`) && strings.Contains(prefix, "prompt_cache_breakpoint")
}

// orderedToolResults checks that the incremental turn answers both tools in request order.
func orderedToolResults(delta socketRequest) bool {
	return delta.Previous == "one" && len(delta.Input) == 2 &&
		strings.Contains(string(delta.Input[0]), `"call_id":"a"`) &&
		strings.Contains(string(delta.Input[1]), `"call_id":"b"`)
}

// replayedHistory checks the original prompt, reasoning item, and final tool reply.
func replayedHistory(first, delta, full socketRequest) bool {
	return full.Previous == "" && len(full.Input) == 7 &&
		bytes.Equal(first.Input[0], full.Input[0]) &&
		bytes.Equal(first.Input[1], full.Input[1]) &&
		strings.Contains(string(full.Input[2]), "opaque-secret") &&
		bytes.Equal(delta.Input[1], full.Input[6])
}

// readRecoveryLog checks redaction and decodes the three expected transport attempts.
func readRecoveryLog(t *testing.T, name string) [3]callRecord {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("private-")) || bytes.Contains(data, []byte("opaque-secret")) {
		t.Fatal("sensitive data in log")
	}
	lines := bytes.Split(bytes.TrimSpace(data), []byte("\n"))
	if len(lines) != 3 {
		t.Fatalf("expected 3 logged attempts, got %d", len(lines))
	}
	var records [3]callRecord
	for i, line := range lines {
		if err := json.Unmarshal(line, &records[i]); err != nil {
			t.Fatal(err)
		}
	}
	return records
}

// checkRecoveryTrace checks the invariant prefix, retry mode, and number of billed turns.
func checkRecoveryTrace(t *testing.T, records [3]callRecord, turns int) {
	t.Helper()
	for i, r := range records {
		if r.Transport != "responses_websocket" || r.Prefix == "" || records[0].Prefix != r.Prefix || len(r.Request) == 0 {
			t.Errorf("inconsistent trace for attempt %d", i+1)
		}
	}
	checkRecoveryUsage(t, records, turns)
}

// checkRecoveryUsage verifies that a failed incremental attempt does not count as a model turn.
func checkRecoveryUsage(t *testing.T, records [3]callRecord, turns int) {
	t.Helper()
	initial, failed, replay := records[0], records[1], records[2]
	if len(initial.Tools) != 2 || failed.Status != "error" || !failed.Incremental {
		t.Error("expected a failed incremental request after two tools")
	}
	if replay.Incremental || replay.Usage.Input != 11 || turns != 2 {
		t.Error("incorrect replay or usage accounting")
	}
}

// TestMetadataLogAndStalledRepair checks trace metadata and the stopping rule for stalled
// repairs.
func TestMetadataLogAndStalledRepair(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "calls.jsonl")
	log, err := openCallLog(name, false)
	if err != nil {
		t.Fatal(err)
	}
	checkLogPermissions(t, name)
	server := httptest.NewServer(http.HandlerFunc(stalledReply))
	defer server.Close()
	client := testClient(t, server.URL, "demo")
	client.log = log
	if _, err := client.complete(t.Context(), testResponsesPart()); err != nil {
		t.Fatal(err)
	}
	if err := log.close(); err != nil {
		t.Fatal(err)
	}
	checkMetadataOnly(t, name)
	if u := client.usage; u.Turns != 2 || u.Cached != 1600 || u.Written != 400 {
		t.Fatalf("stalled repair or cache usage error: %+v", u)
	}
}

// stalledReply returns the same invalid proposal with fixed prompt-cache usage.
func stalledReply(w http.ResponseWriter, _ *http.Request) {
	answer := message{Content: `{"parts":[],"field":"private-answer"}`}
	json.NewEncoder(w).Encode(map[string]any{
		"choices": []map[string]message{{"message": answer}},
		"usage": map[string]any{
			"prompt_tokens":     1200,
			"completion_tokens": 3,
			"prompt_tokens_details": map[string]int{
				"cached_tokens":      800,
				"cache_write_tokens": 200,
			},
		},
	})
}

// checkMetadataOnly checks that the two log entries exclude both input and reply text.
func checkMetadataOnly(t *testing.T, name string) {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil || bytes.Count(data, []byte("\n")) != 2 ||
		bytes.Contains(data, []byte("changed()")) ||
		bytes.Contains(data, []byte("private-answer")) {
		t.Fatalf("unexpected metadata log: %v", err)
	}
}

// TestPromptCacheModesKeepTheSameDeveloperPrefix checks that different caching policies leave the
// developer prefix unchanged.
func TestPromptCacheModesKeepTheSameDeveloperPrefix(t *testing.T) {
	c := testClient(t, "", "gpt-6.2-sol")
	var first []byte
	// Check the cache policy as the previous batch's turn count changes.
	for i, tc := range []struct {
		last int    // Number of turns in the preceding batch.
		mode string // Expected prompt cache mode.
	}{{0, "implicit"}, {1, "explicit"}, {2, "implicit"}} {
		c.batch, c.turn = i+1, tc.last
		req := responseRequest{Instructions: briefPrompt}
		c.startResponses(&req, fmt.Sprintf("different patch %d", i))
		if len(req.Input) != 2 {
			t.Fatal("expected a developer prefix and patch")
		}
		if i == 0 {
			first = req.Input[0]
			want, _ := json.Marshal(briefPrompt)
			if !bytes.Contains(first, want) {
				t.Fatal("unexpected instructions appended to the numbered prompt")
			}
		}
		if !bytes.Equal(first, req.Input[0]) || req.CacheOptions["mode"] != tc.mode || strings.Contains(string(first), "different patch") {
			t.Fatal("changed prefix or wrong cache write policy")
		}
	}
}

// TestCustomEndpointCacheOptions checks that a custom endpoint receives no provider cache options.
func TestCustomEndpointCacheOptions(t *testing.T) {
	c := testClient(t, "", "gpt-6.2-sol")
	c.official = false
	req := responseRequest{Instructions: briefPrompt}
	c.startResponses(&req, "patch")
	if len(req.Input) != 1 || req.CacheOptions != nil || req.CacheKey != "" || req.Instructions != briefPrompt {
		t.Fatal("provider-specific options on a custom endpoint")
	}
}

// TestLogRemovesEchoedKeyAndReasoning checks that logged content excludes echoed credentials and
// opaque reasoning.
func TestLogRemovesEchoedKeyAndReasoning(t *testing.T) {
	input := `[
  {"type":"message","content":"reflected k<y"},
  {"type":"reasoning","summary":"hidden","encrypted_content":"opaque"}
]`
	data := safeContent([]byte(input), newSecretString("k<y"))
	if string(data) != `[{"content":"reflected [REDACTED]","type":"message"},{"type":"reasoning"}]` {
		t.Fatal("logged sensitive content")
	}
}

// TestWebsocketRateLimitDoesNotReplay verifies that a rate-limited socket request is never sent
// twice.
func TestWebsocketRateLimitDoesNotReplay(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "private", http.StatusTooManyRequests)
	}))
	defer server.Close()
	client := testClient(t, server.URL+"/responses", "example")
	client.jobs = 2
	client.useWebSocket = true
	patch := addedSource("a.md", strings.Repeat("a", 8000)) + addedSource("b.md", strings.Repeat("b", 8000))
	files, err := review.ParseDiff([]byte(patch))
	if err != nil {
		t.Fatal(err)
	}
	notice, err := summarize(t.Context(), client, files)
	if err != nil || !strings.Contains(notice, "HTTP 429") || calls.Load() != 1 {
		t.Fatalf("rate limit replayed: %d calls %v %s", calls.Load(), err, notice)
	}
}

// TestBlankProseDoesNotTriggerRepair checks that empty prose does not cause an unnecessary model
// turn.
func TestBlankProseDoesNotTriggerRepair(t *testing.T) {
	rows := []review.Line{{Kind: "+", Text: "", New: 1}}
	a := newCoverageAgent([]part{{ID: 1, Path: "file.md", Documentation: true, lines: rows}})
	const draft = `{"parts":[{"id":1,"blocks":[{"end":1,"brief":"spurious preview"}]}]}`
	if feedback := a.proposal(draft); feedback != "" || !a.result().Parts[0].Blocks[0].Keep {
		t.Fatal("repaired a blank line")
	}
}

// checkLogPermissions verifies that call logs are private and cannot overwrite an existing trace.
func checkLogPermissions(t *testing.T, name string) {
	t.Helper()
	if _, err := openCallLog(name, true); !errors.Is(err, os.ErrExist) {
		t.Fatal("overwrote existing file")
	}
	if info, err := os.Stat(name); err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("call log must be private")
	}
}
