package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dense-analysis/crumb/internal/provider"
	"github.com/dense-analysis/crumb/internal/review"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// socketRequest exposes continuation fields to the test server.
type socketRequest struct {
	Stream          string `json:"stream_id"`            // Identifies a concurrent worker.
	Type            string `json:"type"`                 // Expected WebSocket event name.
	Previous        string `json:"previous_response_id"` // Response ID reused for an incremental request.
	responseRequest        // Request fields shared with the HTTP transport.
}

// testSocket exchanges provider events during one bounded test connection.
type testSocket struct {
	t    *testing.T      // Test receiving transport errors.
	ctx  context.Context // Deadline for all reads and writes.
	conn *websocket.Conn // Server side of the connection.
}

// serveSocket upgrades the request and closes the connection after the scripted exchange.
func serveSocket(t *testing.T, w http.ResponseWriter, r *http.Request, exchange func(testSocket)) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		t.Errorf("accept socket: %v", err)
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	exchange(testSocket{t: t, ctx: ctx, conn: conn})
}

// read decodes the next request and reports a transport failure to the test.
func (s testSocket) read() (socketRequest, bool) {
	s.t.Helper()
	var req socketRequest
	if err := wsjson.Read(s.ctx, s.conn, &req); err != nil {
		s.t.Errorf("read socket request: %v", err)
		return req, false
	}
	return req, true
}

// send writes one provider event and reports whether the write succeeded.
func (s testSocket) send(event any) bool {
	s.t.Helper()
	if err := wsjson.Write(s.ctx, s.conn, event); err != nil {
		s.t.Errorf("write socket response: %v", err)
		return false
	}
	return true
}

// complete sends a successful reply with fixed token counts for usage assertions.
func (s testSocket) complete(id string, items ...any) bool {
	return s.send(map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"id":     id,
			"output": items,
			"usage":  map[string]int{"input_tokens": 11, "output_tokens": 6},
		},
	})
}

// testResponsesProposal builds a sample review proposal in Responses output format.
func testResponsesProposal() map[string]any {
	return textItem(`{"parts":[{"id":1,"blocks":[{"end":1,"replacement":"update()"}]}]}`)
}

// testResponsesPart returns a diff window for the transport tests.
func testResponsesPart() []part {
	window := part{
		ID:    1,
		Rows:  []string{"1 +changed(); changed()"},
		lines: []review.Line{{Kind: "+", Text: "changed(); changed()"}},
	}
	return []part{window}
}

// inspectItem requests the first line of the sample diff.
func inspectItem(id string) map[string]string {
	return toolItem(id, "inspect_diff", map[string]int{"part": 1, "start": 1, "end": 1})
}

// TestResponsesWebSocketReusesConnectionAndSendsIncrementalInputs checks that later turns reuse
// the socket and send only new conversation items.
func TestResponsesWebSocketReusesConnectionAndSendsIncrementalInputs(t *testing.T) {
	var upgrades atomic.Int32
	server := incrementalServer(t, &upgrades)
	defer server.Close()
	client := testClient(t, server.URL+"/v1/responses", "gpt-6.2-sol")
	client.apiKey = newSecretString("test")
	defer client.socket.close()
	client.reasoningEffort, client.useWebSocket = "low", true
	completeSocketBatches(t, client, 2)
	if u := client.usage; u.Turns != 3 || u.Input != 33 || u.Output != 18 || u.Incomplete {
		t.Fatalf("wrong socket usage: %+v", u)
	}
	if upgrades.Load() != 1 {
		t.Fatalf("opened %d connections for two batches", upgrades.Load())
	}
}

// incrementalServer accepts one authenticated connection for two independent batches.
func incrementalServer(t *testing.T, upgrades *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/v1/responses" || r.Header.Get("Authorization") != "Bearer test" {
			t.Errorf("unexpected upgrade request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "invalid test request", http.StatusBadRequest)
			return
		}
		upgrades.Add(1)
		serveSocket(t, w, r, checkIncrementalTurns)
	}))
}

// checkIncrementalTurns checks a full request, its tool continuation, and a new batch.
func checkIncrementalTurns(s testSocket) {
	for turn := 1; turn <= 3; turn++ {
		req, ok := s.read()
		if !ok {
			return
		}
		if req.Type != "response.create" || req.Store || req.Reasoning["effort"] != "low" || len(req.Input) != 1 {
			s.t.Errorf("invalid request on turn %d: %+v", turn, req)
			return
		}
		if !s.replyToTurn(turn, req) {
			return
		}
	}
}

// replyToTurn verifies the input sent on this turn before advancing the conversation.
func (s testSocket) replyToTurn(turn int, request socketRequest) bool {
	input := string(request.Input[0])
	switch turn {
	case 1:
		if request.Previous != "" || !strings.Contains(input, "changed()") {
			s.t.Error("initial turn omitted the diff")
		}
		if !s.send(map[string]string{"type": "response.in_progress"}) {
			return false
		}
		return s.complete("first", inspectItem("inspect"))
	case 2:
		checkObservation(s.t, request.Previous, input)
		return s.complete("second", testResponsesProposal())
	default:
		if request.Previous != "" || !strings.Contains(input, "changed()") {
			s.t.Error("independent batch inherited a previous response")
		}
		return s.complete("third", testResponsesProposal())
	}
}

// checkObservation verifies that a continuation sends only the requested tool output.
func checkObservation(t *testing.T, previous, input string) {
	t.Helper()
	if previous != "first" || !strings.Contains(input, `"type":"function_call_output"`) ||
		!strings.Contains(input, `"call_id":"inspect"`) || !strings.Contains(input, "1 +changed()") {
		t.Errorf("turn did not send only the tool observation: %s", input)
	}
}

// TestResponsesWebSocketFailureReplaysFullHistoryOverHTTP verifies that HTTP recovery sends the
// complete conversation after a socket failure.
func TestResponsesWebSocketFailureReplaysFullHistoryOverHTTP(t *testing.T) {
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			checkHTTPReplay(t, w, r, &posts)
			return
		}
		serveSocket(t, w, r, loseSocketHistory)
	}))
	defer server.Close()
	client := testClient(t, server.URL+"/v1/responses", "gpt-6.2-sol")
	defer client.socket.close()
	client.useWebSocket = true
	result, err := client.complete(t.Context(), testResponsesPart())
	if err != nil || result == nil || len(result.Parts) != 1 || posts.Load() != 1 || !client.socket.unavailable {
		t.Fatalf("HTTP fallback did not finish: %+v, %v", result, err)
	}
}

// checkHTTPReplay verifies that the fallback sends the complete stateless history.
func checkHTTPReplay(t *testing.T, w http.ResponseWriter, r *http.Request, posts *atomic.Int32) {
	var request socketRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Input) != 4 {
		t.Errorf("HTTP fallback did not replay history: %+v (%v)", request, err)
		http.Error(w, "invalid replay", http.StatusBadRequest)
		return
	}
	if request.Previous != "" || request.Type != "" || request.Store ||
		!strings.Contains(string(request.Input[0]), "changed()") ||
		!strings.Contains(string(request.Input[1]), "opaque") ||
		!strings.Contains(string(request.Input[2]), "inspect_diff") ||
		!strings.Contains(string(request.Input[3]), `"function_call_output"`) {
		t.Errorf("incomplete stateless fallback: %+v", request)
	}
	posts.Add(1)
	json.NewEncoder(w).Encode(map[string]any{"output": []any{testResponsesProposal()}})
}

// loseSocketHistory rejects a valid incremental request to force a full replay.
func loseSocketHistory(s testSocket) {
	if _, ok := s.read(); !ok {
		return
	}
	reasoning := map[string]string{"type": "reasoning", "id": "rs_1", "encrypted_content": "opaque"}
	if !s.complete("cached", reasoning, inspectItem("inspect")) {
		return
	}
	followup, ok := s.read()
	if !ok || followup.Previous != "cached" || len(followup.Input) != 1 {
		s.t.Errorf("expected incremental turn before losing socket state: %+v", followup)
		return
	}
	s.send(map[string]string{"type": "error", "code": "previous_response_not_found"})
}

// TestResponsesRejectedUpgradeUsesHTTPForRemainingBatches checks that a rejected upgrade selects
// HTTP for subsequent batches.
func TestResponsesRejectedUpgradeUsesHTTPForRemainingBatches(t *testing.T) {
	var upgrades, posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			upgrades.Add(1)
			http.Error(w, "upgrade unsupported", http.StatusNotImplemented)
			return
		}
		posts.Add(1)
		json.NewEncoder(w).Encode(map[string]any{"output": []any{testResponsesProposal()}})
	}))
	defer server.Close()
	client := testClient(t, server.URL+"/v1/responses", "gpt-6.2-sol")
	defer client.socket.close()
	client.useWebSocket = true
	completeSocketBatches(t, client, 2)
	if upgrades.Load() != 1 || posts.Load() != 2 {
		t.Fatalf("wanted one upgrade and two posts, got %d upgrades and %d posts", upgrades.Load(), posts.Load())
	}
}

// TestRequiredWebSocketDoesNotPostAfterFailure verifies that forcing the socket transport
// prevents HTTP fallback.
func TestRequiredWebSocketDoesNotPostAfterFailure(t *testing.T) {
	for _, stage := range []string{"upgrade", "turn"} {
		t.Run(stage, func(t *testing.T) {
			var attempts atomic.Int32
			server := brokenSocketServer(t, stage, &attempts)
			defer server.Close()
			client := testClient(t, server.URL+"/v1/responses?key=private", "gpt-6.2-sol")
			client.apiKey = newSecretString("test")
			client.useWebSocket, client.requireWebSocket = true, true
			defer client.socket.close()
			for range 2 {
				files, err := review.ParseDiff(dashboardPatch)
				if err != nil {
					t.Fatal(err)
				}
				notice, err := summarize(t.Context(), client, files)
				if !errors.Is(err, errWebSocketRequired) || notice != "" || strings.Contains(err.Error(), "private") {
					t.Fatalf("expected a fatal, sanitized socket error, got %q, %v", notice, err)
				}
			}
			if attempts.Load() != 2 {
				t.Fatal("expected one upgrade per review")
			}
		})
	}
}

// brokenSocketServer fails either the upgrade or the first turn and detects any fallback POST.
func brokenSocketServer(t *testing.T, stage string, attempts *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		if r.Method != http.MethodGet {
			t.Error("unexpected fallback POST")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if stage == "upgrade" {
			http.Error(w, "private rejection", http.StatusBadGateway)
			return
		}
		serveSocket(t, w, r, func(s testSocket) { s.read() })
	}))
}

// TestWebSocketUsesCrumbKeyDespiteOpenAIEnvironment checks that the socket authenticates with the
// configured CRUMB credential.
func TestWebSocketUsesCrumbKeyDespiteOpenAIEnvironment(t *testing.T) {
	isolateDotenv(t)
	t.Setenv("OPENAI_API_KEY", "unrelated-shell-token")
	if err := os.WriteFile(".env", []byte("CRUMB_API_KEY=local-test-token\n"), 0600); err != nil {
		t.Fatal(err)
	}
	values, err := provider.ReadGeneratorSettings()
	if err != nil {
		t.Fatal(err)
	}
	server := credentialSocketServer(t)
	defer server.Close()
	client := testClient(t, server.URL+"/v1/responses", "gpt-6.2-sol")
	client.useWebSocket, client.requireWebSocket = true, true
	client.apiKey, client.keySource, client.missingKey = loadAPIKey(values.Settings, client.endpoint, "auto")
	defer client.socket.close()
	if _, err = client.complete(t.Context(), testResponsesPart()); err != nil || client.usage.Turns != 1 {
		t.Fatalf("expected a successful WebSocket turn, got %v", err)
	}
}

// TestResponsesSocketAuthenticationErrorStopsWithoutReplay verifies that authentication failure
// ends the turn without replay.
func TestResponsesSocketAuthenticationErrorStopsWithoutReplay(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("replayed a rejected credential over HTTP")
			http.Error(w, "unexpected replay", http.StatusBadRequest)
			return
		}
		serveSocket(t, w, r, func(s testSocket) {
			if _, ok := s.read(); !ok {
				return
			}
			s.send(map[string]any{
				"type":   "error",
				"status": 401,
				"error":  map[string]string{"code": "invalid_api_key", "message": "private"},
			})
		})
	}))
	defer server.Close()
	client := testClient(t, server.URL+"/v1/responses", "gpt-6.1-sol")
	client.apiKey = newSecretString("test")
	defer client.socket.close()
	client.useWebSocket = true
	_, err := client.complete(t.Context(), testResponsesPart())
	if _, ok := errors.AsType[*credentialError](err); !ok || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "private") {
		t.Fatal("expected a sanitized authentication error")
	}
}

// completeSocketBatches sends independent reviews and checks each one returns a single part.
func completeSocketBatches(t *testing.T, client *modelClient, count int) {
	t.Helper()
	for range count {
		result, err := client.complete(t.Context(), testResponsesPart())
		if err != nil || result == nil || len(result.Parts) != 1 {
			t.Fatalf("failed to complete review: %+v, %v", result, err)
		}
	}
}

// credentialSocketServer accepts a Sol turn only with the pinned CRUMB key.
func credentialSocketServer(t *testing.T) *httptest.Server {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer local-test-token" {
			t.Error("expected a WebSocket upgrade with the pinned credential")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		serveSocket(t, w, r, func(s testSocket) {
			req, ok := s.read()
			if !ok {
				return
			}
			if req.Type != "response.create" || req.Model != "gpt-6.2-sol" {
				t.Error("expected a Sol request")
			}
			s.complete("test", testResponsesProposal())
		})
	}))
	return server
}
