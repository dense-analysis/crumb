package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/provider"
	"github.com/dense-analysis/crumb/internal/review"
)

// testClient creates an unauthenticated model client without loading local settings.
func testClient(t *testing.T, base, model string) *modelClient {
	t.Helper()
	client, err := newModelClient(provider.GeneratorSettings{Model: model, Settings: provider.Settings{BaseURL: base}})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// summarize applies local and model previews to the files and returns a review notice or error.
func summarize(ctx context.Context, client *modelClient, files []review.File) (string, error) {
	_, notice, err := summarizeFiles(ctx, client, modelFiles(ctx, files, client.localSyntax))
	return notice, err
}

// readInitialChat decodes the system and user messages and checks the first turn's input.
func readInitialChat(t *testing.T, r *http.Request, input any) (chatRequest, bool) {
	t.Helper()
	var req chatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		t.Errorf("decode chat request: %v", err)
		return req, false
	}
	if len(req.Messages) != 2 {
		t.Errorf("got %d messages on the first turn, want 2", len(req.Messages))
		return req, false
	}
	if err := json.Unmarshal([]byte(req.Messages[1].Content), input); err != nil {
		t.Errorf("decode user message: %v", err)
		return req, false
	}
	return req, true
}

// writeChatReply sends one synthetic assistant message to the client under test.
func writeChatReply(w http.ResponseWriter, content string) {
	choice := map[string]message{"message": {Role: "assistant", Content: content}}
	json.NewEncoder(w).Encode(map[string]any{"choices": []any{choice}})
}

// writeChatJSON sends a serialized model answer in a synthetic chat message.
func writeChatJSON(w http.ResponseWriter, answer any) {
	raw, _ := json.Marshal(answer)
	writeChatReply(w, string(raw))
}

//go:embed testdata/dashboard.diff
var dashboardPatch []byte

// TestUnifiedDiffPreservesFilePathsAndRows checks that decoding a patch retains filenames and
// original diff lines.
func TestUnifiedDiffPreservesFilePathsAndRows(t *testing.T) {
	patch := `diff --git "a/old\tname" "b/new\tname"
similarity index 84%
rename from "old\tname"
rename to "new\tname"
--- "a/old\tname"
+++ "b/new\tname"
@@ -8,2 +8,2 @@ heading
 keep
--- still a removed line
+++ still an added line
\ No newline at end of file
diff --git a/my file.bin b/my file.bin
old mode 100644
new mode 100755
`
	files, err := review.ParseDiff([]byte(patch))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].OldPath != "old\tname" || files[0].NewPath != "new\tname" || files[1].Path() != "my file.bin" {
		t.Fatalf("unexpected files: %+v", files)
	}
	if files[0].Added != 1 || files[0].Removed != 1 || !strings.Contains(files[1].Metadata(), "new mode 100755") {
		t.Fatalf("unexpected counts or metadata: %+v", files)
	}
	want := []review.Line{
		{Kind: " ", Old: 8, New: 8, Text: "keep"},
		{Kind: "-", Old: 9, Text: "-- still a removed line"},
		{Kind: "+", New: 9, Text: "++ still an added line", NoNewline: true},
	}
	if got := files[0].Hunks[0].Blocks[0].Lines; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// TestModelKeepsOriginalRowsWhenBriefIsInvalid verifies that rejected previews leave the original
// rows available.
func TestModelKeepsOriginalRowsWhenBriefIsInvalid(t *testing.T) {
	files, err := review.ParseDiff(dashboardPatch)
	if err != nil {
		t.Fatal(err)
	}
	codeHunk := &files[0].Hunks[1]
	codeRows := codeHunk.Blocks[0].Lines
	docsHunk := &files[1].Hunks[0]
	docsRows := docsHunk.Blocks[0].Lines

	server := dashboardServer(t, codeRows[2])
	defer server.Close()
	client := testClient(t, server.URL+"/api/v1/", "test-model")
	client.apiKey = newSecretString("test-key")

	notice, err := summarize(context.Background(), client, files)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(notice, "15 changed rows remain visible in 3 sections") {
		t.Fatalf("unexpected notice: %q", notice)
	}

	checkCodePreview(t, codeHunk, codeRows)
	checkDocumentationPreview(t, docsHunk, docsRows)
}

// dashboardServer returns a draft with missing bindings followed by a corrected preview.
func dashboardServer(t *testing.T, row review.Line) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		messages := dashboardMessages(t, r)
		if len(messages) < 2 {
			return
		}
		if !checkDashboardParts(t, messages[1].Content, row) {
			return
		}
		content := `{"parts":[{"id":2,"blocks":[{"end":15,"replacement":"const [query, projects] = dashboardHooks()"}]}]}`
		if len(messages) > 2 {
			if len(messages) < 4 {
				t.Error("missing repair message")
				return
			}
			for _, name := range []string{"showArchived", "setShowArchived", "visibleProjects"} {
				if !strings.Contains(messages[3].Content, name) {
					t.Errorf("missing feedback for %s: %s", name, messages[3].Content)
				}
			}
			content = `{"parts":[
				{"id": 3, "blocks": [{
					"end": 10,
					"brief": "Search by project name. Select **Show archived** to include archived projects."
				}]},
				{"id": 2, "blocks": [{
					"end": 15,
					"replacement": "const [showArchived, setShowArchived, visibleProjects] = useArchiveFilter(projects, query)",
					"focus": "performance"
				}]}
			]}`
		}
		writeChatReply(w, content)
	}))
}

// dashboardMessages decodes the prompt and verifies the default reasoning setting is omitted.
func dashboardMessages(t *testing.T, r *http.Request) []message {
	var request struct {
		Model           string          // Requested model ID.
		Messages        []message       // Prompt and repair history.
		ReasoningEffort json.RawMessage `json:"reasoning_effort"` // Presence of an explicit reasoning level.
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Model != "test-model" || len(request.Messages) < 2 {
		t.Errorf("invalid request: %v", err)
		return nil
	}
	if request.ReasoningEffort != nil {
		t.Error("reasoning_effort must be omitted by default")
	}
	return request.Messages
}

// checkDashboardParts checks the submitted source and documentation windows.
func checkDashboardParts(t *testing.T, content string, row review.Line) bool {
	var input []part
	// The final TSX fragment cannot be parsed in isolation. It stays open
	// locally even when the adjacent parts can be reviewed.
	if err := json.Unmarshal([]byte(content), &input); err != nil {
		t.Error(err)
		return false
	}
	if len(input) != 3 || !input[2].Documentation {
		t.Errorf("expected two source parts and one documentation part, got %+v", input)
		return false
	}
	if got := input[1].Rows[2]; got != "3 "+string(row.Kind)+row.Text {
		t.Errorf("unexpected diff row: %q", got)
	}
	return true
}

// checkCodePreview checks the repaired preview and its original rows.
func checkCodePreview(t *testing.T, codeHunk *review.Hunk, codeRows []review.Line) {
	t.Helper()
	const replacement = "  const [showArchived, setShowArchived, visibleProjects] = useArchiveFilter(projects, query)"
	if len(codeHunk.Blocks) != 1 {
		t.Fatalf("got %d code blocks, want 1", len(codeHunk.Blocks))
	}
	code := codeHunk.Blocks[0]
	if code.Replacement != replacement || code.Focus != "performance" {
		t.Errorf("unexpected code preview: %q, focus %q", code.Replacement, code.Focus)
	}
	if !reflect.DeepEqual(code.Lines, codeRows) {
		t.Error("code preview changed the underlying lines")
	}
}

// checkDocumentationPreview checks both the folded and visible portions of the documentation.
func checkDocumentationPreview(t *testing.T, docsHunk *review.Hunk, docsRows []review.Line) {
	t.Helper()
	const brief = "Search by project name. Select **Show archived** to include archived projects."
	docs := docsHunk.Blocks
	if len(docs) != 2 {
		t.Fatalf("got %d documentation blocks, want 2", len(docs))
	}
	if docs[0].Brief != brief || docs[1].Brief != "" {
		t.Errorf("unexpected documentation previews: %q and %q", docs[0].Brief, docs[1].Brief)
	}
	if !reflect.DeepEqual(docs[0].Lines, docsRows[:10]) || !reflect.DeepEqual(docs[1].Lines, docsRows[10:]) {
		t.Error("documentation split changed the underlying lines")
	}
}

// TestSourceBlocksUseMultilineReplacementCode checks that multiline code previews survive
// artifact generation.
func TestSourceBlocksUseMultilineReplacementCode(t *testing.T) {
	lines := []review.Line{
		{Kind: " ", Text: "class SomeModel(models.Model):"},
		{Kind: "-", Text: "    name = models.TextField()"},
		{Kind: "+", Text: "    name = models.CharField(max_length=120)"},
		{Kind: "+", Text: "    count = models.IntegerField(default=0)"},
	}
	replacement := "class SomeModel:\n    name: str\n    count: int"
	got := applyBriefs(lines, []modelBlock{{End: len(lines), Preview: review.Preview{Replacement: replacement}}}, false)
	if len(got) != 1 || got[0].Replacement != replacement || !reflect.DeepEqual(got[0].Lines, lines) {
		t.Fatal("multiline replacement or original rows changed")
	}
	if got := applyBriefs(lines, []modelBlock{{End: len(lines), Preview: review.Preview{Brief: "Add new fields."}}}, false); got != nil {
		t.Fatal("accepted a prose summary for source code")
	}
	if got := applyBriefs(lines, []modelBlock{{End: len(lines), Preview: review.Preview{Brief: "Condense this paragraph."}}}, true); len(got) != 1 {
		t.Fatal("rejected a documentation brief")
	}
}

// TestConciseExpressionCoversEntireChange checks that a short preview can represent a complete
// change.
func TestConciseExpressionCoversEntireChange(t *testing.T) {
	lines := []review.Line{
		{Kind: "+", Text: "if key := env(\"CRUMB_API_KEY\"); key != \"\" {"},
		{Kind: "+", Text: "    return key, nil"},
		{Kind: "+", Text: "}"},
		{Kind: "+", Text: "return loadEndpointKeyringKey(endpoint)"},
	}
	const expression = `return resolveAPIKey(endpoint, "CRUMB_API_KEY")`
	got := applyBriefs(lines, []modelBlock{{End: len(lines), Preview: review.Preview{Replacement: expression}}}, false)
	if len(got) != 1 || got[0].Replacement != expression || !reflect.DeepEqual(got[0].Lines, lines) {
		t.Fatal("the expression must expand to all original rows")
	}
}

// roundTripFixture checks that the generated artifact preserves the exact patch.
func roundTripFixture(t *testing.T, result review.Review, patch []byte, title string) review.Review {
	t.Helper()
	var artifact bytes.Buffer
	if err := review.WriteArtifact(&artifact, result, patch); err != nil {
		t.Fatal(err)
	}
	decoded, raw, err := review.ReadArtifact(artifact.Bytes(), title)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, patch) {
		t.Fatal("original patch did not round trip")
	}
	return decoded
}

// parseFixture parses a synthetic patch into fresh files for one test case.
func parseFixture(t *testing.T, patch string) []review.File {
	t.Helper()
	files, err := review.ParseDiff([]byte(patch))
	if err != nil {
		t.Fatal(err)
	}
	return files
}
