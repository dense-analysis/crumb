package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// TestSolDefaults checks the default protocol used to contact the official endpoint.
func TestSolDefaults(t *testing.T) {
	official := testClient(t, "", "gpt-6.2-sol")
	if !official.responses || !official.useWebSocket {
		t.Fatal("official Sol should start with Responses over WebSocket")
	}
}

// TestSolRepairsCoverageWithResponsesToolObservations checks that a Responses tool observation
// leads to a corrected review.
func TestSolRepairsCoverageWithResponsesToolObservations(t *testing.T) {
	var turns atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request responseRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || !validRepairRequest(r, request) {
			t.Errorf("invalid Responses request: %v", err)
			http.Error(w, "invalid test request", http.StatusBadRequest)
			return
		}
		output := repairReply(t, turns.Add(1), request.Input)
		json.NewEncoder(w).Encode(map[string]any{
			"output": output,
			"usage":  map[string]int{"input_tokens": 31, "output_tokens": 7},
		})
	}))
	defer server.Close()

	client := testClient(t, server.URL+"/v1/responses", "gpt-6.2-sol")
	client.reasoningEffort = "low"
	parts := []part{{ID: 1}, {ID: 2}}
	for i := range parts {
		for range 12 {
			parts[i].Rows = append(parts[i].Rows, fmt.Sprintf("%d +newRow()", len(parts[i].Rows)+1))
			parts[i].lines = append(parts[i].lines, review.Line{Kind: "+", Text: "newRow()"})
		}
	}
	got, err := client.complete(context.Background(), parts)
	if err != nil {
		t.Fatal(err)
	}
	checkRepair(t, client, turns.Load(), parts, got)
}

// validRepairRequest checks the requested reasoning level, tool availability, and privacy settings.
func validRepairRequest(r *http.Request, request responseRequest) bool {
	return r.URL.Path == "/v1/responses" && !request.Store && request.Reasoning["effort"] == "low" &&
		len(request.Tools) == 2 && len(request.Include) == 1 && len(request.Input) > 0
}

// toolItem constructs a function call in the Responses wire format.
func toolItem(id, name string, arguments any) map[string]string {
	raw, _ := json.Marshal(arguments)
	return map[string]string{
		"type":      "function_call",
		"call_id":   id,
		"name":      name,
		"arguments": string(raw),
	}
}

// textItem constructs an assistant message in the Responses wire format.
func textItem(text string) map[string]any {
	return map[string]any{
		"type":    "message",
		"role":    "assistant",
		"content": []map[string]string{{"type": "output_text", "text": text}},
	}
}

// repairReply simulates inspection, a partial draft, and a targeted correction.
func repairReply(t *testing.T, turn int32, input []json.RawMessage) []any {
	last := string(input[len(input)-1])
	switch turn {
	case 1:
		return []any{
			map[string]string{"type": "reasoning", "id": "first-reasoning", "encrypted_content": "opaque"},
			toolItem("inspect", "inspect_diff", map[string]int{"part": 2, "start": 1, "end": 3}),
		}
	case 2:
		checkInspection(t, input)
		const draft = `{"parts":[
  {"id":1,"blocks":[{"end":12,"replacement":"firstChange()"}]},
  {"id":2,"blocks":[
    {"end":4,"replacement":"secondChange()"},
    {"end":12}
  ]}
]}`
		return []any{toolItem("audit", "check_coverage", map[string]string{"proposal": draft})}
	case 3:
		if !strings.Contains(last, `"call_id":"audit"`) || !strings.Contains(last, "4/12 changed rows folded") {
			t.Errorf("expected coverage to pinpoint the missing rows: %s", last)
		}
		const repaired = `{"parts":[{"id":2,"blocks":[{"end":12,"replacement":"completeSecondChange()"}]}]}`
		return []any{textItem(repaired)}
	default:
		t.Errorf("unexpected extra agent turn %d", turn)
	}
	return nil
}

// checkInspection checks for the original reasoning and the requested diff rows.
func checkInspection(t *testing.T, input []json.RawMessage) {
	t.Helper()
	last := input[len(input)-1]
	if !strings.Contains(string(last), "newRow") ||
		!strings.Contains(string(last), `"call_id":"inspect"`) || len(input) != 4 ||
		!strings.Contains(string(input[1]), "opaque") {
		t.Error("inspection output or reasoning history was lost")
	}
}

// checkRepair verifies usage, both accepted previews, and the original source rows.
func checkRepair(t *testing.T, client *modelClient, turns int32, parts []part, got *completion) {
	t.Helper()
	if u := client.usage; u.Turns != 3 || u.Input != 93 || u.Output != 21 || u.Incomplete {
		t.Fatalf("wrong Responses usage: %+v", u)
	}
	if turns != 3 || len(got.Parts) != 2 ||
		got.Parts[0].Blocks[0].Replacement != "firstChange()" ||
		got.Parts[1].Blocks[0].Replacement != "completeSecondChange()" {
		t.Fatalf("missing accepted repairs: %+v", got)
	}
	checkRepairRows(t, parts, got)
}

// checkRepairRows verifies that applying the repaired previews preserves each source row.
func checkRepairRows(t *testing.T, parts []part, got *completion) {
	t.Helper()
	for i, p := range got.Parts {
		blocks := applyBriefs(parts[i].lines, p.Blocks, false)
		if len(blocks) != 1 || !reflect.DeepEqual(blocks[0].Lines, parts[i].lines) {
			t.Fatal("repair changed original rows")
		}
	}
}

// TestChatAgentReactsWithoutNativeToolSupport checks that a text-encoded tool request receives an
// observation in chat.
func TestChatAgentReactsWithoutNativeToolSupport(t *testing.T) {
	var turns atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request chatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Tools) != 0 || len(request.Messages) < 2 {
			t.Errorf("invalid Chat Completions request: %v", err)
			http.Error(w, "invalid test request", http.StatusBadRequest)
			return
		}
		last := request.Messages[len(request.Messages)-1].Content
		writeChatReply(w, chatRepairReply(t, turns.Add(1), last))
	}))
	defer server.Close()
	client := testClient(t, server.URL, "test-model")
	p := part{
		ID:   1,
		Rows: []string{"1 +first()", "2 +secondOperation()"},
		lines: []review.Line{
			{Kind: "+", Text: "first()"},
			{Kind: "+", Text: "secondOperation()"},
		},
	}
	got, err := client.complete(t.Context(), []part{p})
	if err != nil || len(got.Parts) != 1 || got.Parts[0].Blocks[0].Replacement != "updateBoth()" || turns.Load() != 3 {
		t.Fatalf("expected a repaired Chat Completions draft: %+v (%v)", got, err)
	}
}

// chatRepairReply checks tool observations and returns the next draft for a text-only chat.
func chatRepairReply(t *testing.T, turn int32, last string) string {
	var content string
	switch turn {
	case 1:
		content = `{"tool":"inspect_diff","arguments":{"part":1,"start":1,"end":1}}`
	case 2:
		if !strings.Contains(last, "1 +first()") {
			t.Errorf("missing tool observation: %q", last)
		}
		content = `{"parts":[]}`
	case 3:
		if !strings.Contains(last, "part 1: missing or invalid partition") {
			t.Errorf("missing repair instructions: %q", last)
		}
		content = `{"parts":[{"id":1,"blocks":[{"end":2,"replacement":"updateBoth()"}]}]}`
	default:
		t.Errorf("unexpected extra agent turn %d", turn)
	}
	return content
}

// TestRepairRetainsValidBlocksWithinPart checks that repairs preserve previously accepted rows
// within a part.
func TestRepairRetainsValidBlocksWithinPart(t *testing.T) {
	var lines []review.Line
	for index := range 12 {
		lines = append(lines, review.Line{Kind: "+", Text: "run()", New: index + 1})
	}
	agent := newCoverageAgent([]part{{ID: 1, lines: lines}})
	feedback := agent.proposal(`{"parts":[{"id":1,"blocks":[{"end":6,"replacement":"prepare()"},{"end":12}]}]}`)
	if !strings.Contains(feedback, "7–12") {
		t.Fatalf("expected feedback on the tail: %q", feedback)
	}
	feedback = agent.proposal(`{"parts":[{"id":1,"blocks":[{"end":6},{"end":12,"replacement":"finish()"}]}]}`)
	blocks := agent.result().Parts[0].Blocks
	if feedback != "" || len(blocks) != 2 || blocks[0].Replacement != "prepare()" || blocks[1].Replacement != "finish()" {
		t.Fatalf("lost a valid fold during repair: %+v, %q", blocks, feedback)
	}
}

// TestMarkdownRepairPreservesDocumentStructure checks that prose repairs retain the shape of
// Markdown sections.
func TestMarkdownRepairPreservesDocumentStructure(t *testing.T) {
	const source = `## Configuring project filters
Choose which projects to include.
- Include archived projects in results.`
	rows := syntaxFixture("guide.md", source).lines
	agent := newCoverageAgent([]part{{ID: 1, Path: "guide.md", lines: rows, Documentation: true}})
	feedback := agent.proposal(`{"parts":[{"id":1,"blocks":[{"end":3,"brief":"Describes filters."}]}]}`)
	if !strings.Contains(feedback, "Markdown") || agent.result().Parts[0].Blocks[0].Brief != "" {
		t.Fatalf("accepted a flattened heading and list: %q", feedback)
	}
	feedback = agent.proposal(`{"parts":[{"id":1,"blocks":[
  {"end":1,"brief":"## Filters"},
  {"end":2,"brief":"Choose projects."},
  {"end":3,"brief":"- Include archived projects."}
]}]}`)
	if feedback != "" || agent.scores[1].folded != 3 {
		t.Fatalf("rejected valid Markdown repair: %q", feedback)
	}
	if fitsProse("guide.md", rows[2:], "Include archived projects.") || fitsProse("guide.md", rows[:2], "## Filters") {
		t.Fatal("lost a list marker or hid a paragraph in a heading")
	}
}

// TestUnparseableBatchDoesNotCallModel verifies that a batch with no eligible code incurs no
// model calls.
func TestUnparseableBatchDoesNotCallModel(t *testing.T) {
	source := syntaxFixture("fragment.go", "\t} else {\n\t\tdoWork(")
	client := &modelClient{}
	result, err := client.complete(context.Background(), []part{{ID: 1, lines: source.lines, syntax: source}})
	if err != nil || len(result.Parts) != 0 || len(result.Groups) != 0 {
		t.Fatalf("expected unmodified rows, got %+v (%v)", result, err)
	}
}

// TestPassingCoverageToolFinishesBatch verifies that a successful tool check ends the batch
// without another turn.
func TestPassingCoverageToolFinishesBatch(t *testing.T) {
	var turns atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turns.Add(1)
		const proposal = `{"parts":[{"id":1,"blocks":[{"end":6,"keep":true},{"end":7,"replacement":"run()"}]}]}`
		writeChatJSON(w, map[string]any{
			"tool":      "check_coverage",
			"arguments": map[string]string{"proposal": proposal},
		})
	}))
	defer server.Close()
	client := testClient(t, server.URL, "test")
	source := syntaxFixture("a.js", strings.Repeat("import 'module';\n", 6)+"performLongOperation()")
	result, err := client.complete(t.Context(), []part{{ID: 1, lines: source.lines, syntax: source}})
	if err != nil || turns.Load() != 1 || len(result.Parts) != 1 {
		t.Fatalf("unexpected result after %d turns: %+v, %v", turns.Load(), result, err)
	}
	blocks := result.Parts[0].Blocks
	if len(blocks) != 2 || !blocks[0].Keep || blocks[1].Replacement != "run()" {
		t.Fatalf("unexpected blocks after coverage check: %+v", blocks)
	}
}
