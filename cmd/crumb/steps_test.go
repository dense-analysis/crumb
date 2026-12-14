package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// The model only supplies a name. Its reply cannot choose the fold boundaries,
// function arguments or destination variable in this mode.
func TestNamedTransformations(t *testing.T) {
	// Check that naming a transformation preserves the inferred call site.
	for _, tc := range []struct {
		name    string // Source filename selecting the transformation language.
		source  string // Original code supplied to the planner.
		preview string // Expected call reconstructed from the suggested name.
	}{
		{"tasks.go", `package work

import "time"

type Task struct { Deadline time.Time; Done bool }

func Pending(tasks []Task) []Task {
    pending := make([]Task, 0, len(tasks))
    for _, task := range tasks {
        if !task.Done {
            pending = append(pending, task)
        }
    }
    return pending
}`, "pending := filterOpenTasks(tasks)"},
		{"tasks.ts", `export function filter(tasks: Task[], threshold: number) {
    const filtered = [];
    for (const task of tasks) {
        if (task.priority > threshold) filtered.push(task);
    }
    return filtered;
}`, "const filtered = filterOpenTasks(tasks, threshold);"},
		{"tasks.py", `def run(tasks):
    filtered = []
    for task in tasks:
        if task.is_open():
            filtered.append(task)
    return filtered`, "filtered = filterOpenTasks(tasks)"},
		{"tasks.rs", `fn selected(tasks: Vec<Task>) -> Vec<Task> {
    let mut filtered = Vec::new();
    for task in tasks {
        let open = task.is_open();
        if open { filtered.push(task); }
    }
    let mut checked = Vec::new();
    for open in filtered {
        if open.valid() { checked.push(open); }
    }
    checked
}`, "let mut checked = filterOpenTasks(filtered);"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			patch := []byte(addedSource(tc.name, tc.source))
			files := parseFixture(t, string(patch))
			server := namingServer(t)
			defer server.Close()
			client := testClient(t, server.URL, "demo")
			if notice, err := summarize(t.Context(), client, files); err != nil || notice != "" || client.usage.Turns != 1 {
				t.Fatalf("%s %v: %+v", notice, err, client.usage)
			}
			got := roundTripFixture(t, review.Review{Files: files}, patch, "tasks")
			var previews []string
			for _, block := range got.Files[0].Hunks[0].Blocks {
				previews = append(previews, strings.TrimSpace(block.Replacement))
			}
			if !slices.Contains(previews, tc.preview) {
				t.Errorf("want %q in %q", tc.preview, previews)
			}
		})
	}
}

// namingServer verifies the naming budget and supplies one helper name per operation.
func namingServer(t *testing.T) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in []stepFile
		req, ok := readInitialChat(t, r, &in)
		if !ok || req.Messages[0].Content != namingPrompt || len(in) != 1 {
			t.Error("expected a single naming request")
			http.Error(w, "unexpected request", 400)
			return
		}
		if strings.Contains(req.Messages[1].Content, "type Task struct") || strings.Contains(req.Messages[1].Content, "import ") {
			t.Error("open boilerplate in request")
		}
		if req.MaxTokens != 128+32*len(in[0].Steps) {
			t.Error("unexpected naming budget")
		}
		answers := map[string]string{}
		for _, s := range in[0].Steps {
			answers[fmt.Sprint(s.ID)] = "filterOpenTasks"
		}
		writeChatJSON(w, answers)
	}))
}

// TestStepRepliesStayOnTheirSource verifies that answers for another source range are rejected.
func TestStepRepliesStayOnTheirSource(t *testing.T) {
	store := &stepInput{Source: `keyring.Set(service, account, key)`}
	decode := &stepInput{Source: `json.Unmarshal(data, &result)`}
	siblings := []*stepInput{store, decode}
	if !misplacedName(store, siblings, "parseJSON") ||
		misplacedName(decode, siblings, "parseJSON") ||
		misplacedName(store, siblings, "persistCredential") {
		t.Fatal("helper attributed to the wrong source")
	}
	firstFile := &stepInput{Source: "result.Review = metadata", file: "codec.go"}
	nextFile := &stepInput{Source: "ui := newTerminalReview(result)", file: "ui.go"}
	if !misplacedName(firstFile, []*stepInput{firstFile, nextFile}, "buildTerminalReview") {
		t.Fatal("shared noun masked a much better match in another file")
	}
}

// TestWrappedAnswers checks that only one exact filename can wrap a reply.
func TestWrappedAnswers(t *testing.T) {
	if got := decodeWrappedAnswers(`{"a.go":{"1":"mergeWindows"}}`, "a.go"); got["1"] != "mergeWindows" {
		t.Fatal(got)
	}
	for _, input := range []string{`{"other.go":{"1":"wrong"}}`, `{"a.go":{"1":"bad"},"a.go":{"1":"bad"}}`} {
		if got := decodeWrappedAnswers(input, "a.go"); len(got) != 0 {
			t.Fatalf("unsafe wrapper %v", got)
		}
	}
}

// TestGroundedPreview checks that Go previews refer to the original inputs and outputs.
func TestGroundedPreview(t *testing.T) {
	s := stepInput{file: "input.go", Source: "file, err := os.Open(path)\nif err != nil { return err }"}
	for _, bad := range []string{
		"file := func() *os.File",
		"file := activeItemsSortedByDate(records)",
		"writeReceipt(order, data)",
		"file, err := os.Open(path)",
	} {
		if got := s.preview(bad); got != "" {
			t.Errorf("unrelated or partial call %q", got)
		}
	}
	if got := s.preview("file, err := openChecked(path)"); got == "" {
		t.Error("rejected grounded call")
	}
	if got := (stepInput{file: "a.go"}).preview("compareQualities"); got != "" {
		t.Fatalf("unsafe bare identifier %q", got)
	}
}

// TestTruncatedStepAnswers checks that only complete, unambiguous replies survive.
func TestTruncatedStepAnswers(t *testing.T) {
	answers := decodeStepAnswers(`{"2":"ok","1":"bad","1":"also bad","3":false,"4":"cut`)
	if len(answers) != 1 || answers["2"] != "ok" {
		t.Fatalf("unsafe salvage: %v", answers)
	}
	answers = decodeStepAnswers(`{"1":"read"}, {"2":"write"}, {"1":"repeat"}`)
	if len(answers) != 1 || answers["2"] != "write" {
		t.Fatalf("unsafe split reply: %v", answers)
	}
	answers = decodeStepAnswers("```json\n{\"1\":\"done\",\"2\":\"cut")
	if len(answers) != 1 || answers["1"] != "done" {
		t.Fatalf("lost a complete entry in an unfinished fence: %v", answers)
	}
}

// TestParagraphPreview checks paragraph attribution and restores omitted list markers.
func TestParagraphPreview(t *testing.T) {
	first := stepInput{ID: 1, Source: "- Print a monthly statement for each existing account."}
	second := stepInput{ID: 2, Source: "The decoder accepts three different archive formats and validates each digest."}
	parts := []part{{steps: []stepInput{first, second}}}
	const preview = "Decoder validates archive formats."
	if !belongsElsewhere(parts, first, preview) || belongsElsewhere(parts, second, preview) {
		t.Error("a displaced summary must not be attached to the wrong list item")
	}
	if got := restoreListMarker(first.Source, "Print monthly statements."); got != "- Print monthly statements." {
		t.Fatal(got)
	}
	if got := restoreListMarker("1. Run checks.", "- Run tests."); got != "- Run tests." {
		t.Fatal("must not overwrite a conflicting marker")
	}
}

// TestSupportedDetails checks that previews cannot invent options, limits, or defaults.
func TestSupportedDetails(t *testing.T) {
	source := "If the connection fails, retry over HTTP. Use `-jobs` for up to 16 workers."
	for _, invented := range []string{"Use HTTP by default.", "Use -force.", "Use 17 workers.", "Always use HTTP."} {
		if supportedDetails(source, invented) {
			t.Errorf("accepted an unsupported detail in %q", invented)
		}
	}
	if !supportedDetails(source, "-jobs allows up to 16 workers.") {
		t.Error("rejected an existing option and limit")
	}
}

// TestInsertionPlansKeepEdgeContext checks that planned insertions leave unchanged surrounding
// rows visible.
func TestInsertionPlansKeepEdgeContext(t *testing.T) {
	rows := []review.Line{{Kind: " ", Text: "// preceding comment"}}
	const inserted = `func Total(items []int) int {
    total := 0
    for _, value := range items {
        total += positiveContribution(value)
    }
    return total
}`
	for line := range strings.SplitSeq(inserted, "\n") {
		rows = append(rows, review.Line{Kind: "+", Text: line})
	}
	rows = append(rows, review.Line{Kind: " ", Text: "// unrelated comment"})
	spans := stepRanges(t.Context(), "a.go", rows)
	if len(spans) != 1 || spans[0].first != 2 || spans[0].end != 6 {
		t.Fatalf("wrong insertion: %+v", spans)
	}
	rows[1].Kind = "-"
	if len(stepRanges(t.Context(), "a.go", rows)) != 0 {
		t.Error("mixed edits need the numbered diff")
	}
}

// TestPlanningPreservesCleanupAndFences checks that planning respects cleanup statements and
// Markdown code fences.
func TestPlanningPreservesCleanupAndFences(t *testing.T) {
	spans := goSteps(strings.Split(`func appendLine(name string, text []byte) error {
    f, err := os.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
    if err != nil {
        return err
    }
    defer f.Close()
    go trackWrite(name)
    if shouldAbort() {
        reportFailureAndCleanUp()
        os.Exit(1)
    }
    _, err = f.Write(text)
    return err
}`, "\n"))
	if len(spans) != 1 || spans[0].first != 1 || spans[0].end != 5 {
		t.Fatalf("cleanup or concurrency hidden: %+v", spans)
	}

	source := "# Example\n\nSee below.\n\n~~~\n" + strings.Repeat("private example ", 16) + "\n~~~"
	files := parseFixture(t, addedSource("example.md", source))
	client := testClient(t, "http://127.0.0.1:1", "demo")
	if notice, err := summarize(t.Context(), client, files); err != nil || notice != "" || client.usage.Turns != 0 {
		t.Fatalf("unnecessary model request: %q %v", notice, err)
	}
}

// TestPlannedGoErrorFlow checks that a synthetic Go call preserves the original error path.
func TestPlannedGoErrorFlow(t *testing.T) {
	files, err := review.ParseDiff([]byte(addedSource("receipt.go", `package receipts
func (s *store) create(input []byte) ([]byte, error) {
    receipt, err := s.read(input)
    if err != nil {
        return nil, err
    }
    if len(receipt) > 512 {
        return nil, errors.New("receipt too large")
    }
    if s.compress {
        receipt, err = s.deflate(receipt)
        if err != nil {
            return nil, err
        }
    }
    return receipt, nil
}`)))
	if err != nil {
		t.Fatal(err)
	}
	bindings, _ := indexSource(files[0])
	lines := files[0].Hunks[0].Blocks[0].Lines
	parts := plannedParts(part{Path: "receipt.go", lines: lines, bindings: bindings}, stepRanges(t.Context(), "receipt.go", lines), stepLoad{})
	if len(parts) != 1 || len(parts[0].steps) != 1 {
		t.Fatalf("wrong plan %+v", parts)
	}
	step := parts[0].steps[0]
	const want = "receipt, err := s.readBoundedAndMaybeDeflate(input, 512)\nif err != nil { return nil, err }"
	if got := step.preview("readBoundedAndMaybeDeflate"); got != want {
		t.Fatalf("lost receiver, limit or failure: got %q for %q", got, want)
	}
}

// TestMixedPlanRetainsNamesOnFailure verifies that accepted helper names survive failure of a
// separate request.
func TestMixedPlanRetainsNamesOnFailure(t *testing.T) {
	const source = `package stats
func summarize(items []int) int {
    total := 0
    for _, item := range items {
        total += positiveContribution(item)
    }

    if total > 200 {
        recordOverflow(total)
        return maxAllowedValue
    }
    return total
}`
	files := parseFixture(t, addedSource("stats.go", source))
	var calls atomic.Int32
	server := failedPreviewServer(t, &calls)
	defer server.Close()
	c := testClient(t, server.URL, "demo")
	notice, err := summarize(t.Context(), c, files)
	if err != nil || !strings.Contains(notice, "503") || calls.Load() != 2 {
		t.Fatalf("calls %d, notice %q, error %v", calls.Load(), notice, err)
	}
	var summaries []string
	for _, b := range files[0].Hunks[0].Blocks {
		if b.Replacement != "" {
			summaries = append(summaries, strings.TrimSpace(b.Replacement))
		}
	}
	if !slices.Equal(summaries, []string{"total := sumPositive(items)"}) {
		t.Fatalf("unexpected summaries %q", summaries)
	}
}

// failedPreviewServer accepts name requests while failing full preview requests.
func failedPreviewServer(t *testing.T, calls *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input []stepFile
		q, ok := readInitialChat(t, r, &input)
		if !ok {
			return
		}
		calls.Add(1)
		if q.Messages[0].Content == stepPrompt {
			http.Error(w, "unavailable", 503)
			return
		}
		if q.Messages[0].Content != namingPrompt || strings.Contains(q.Messages[1].Content, "recordOverflow") {
			t.Error("wrong mode")
		}
		writeChatReply(w, `{"1":"sumPositive","2":"malicious"}`)
	}))
}

// TestPlannedBatchesRetainEachRowExactlyOnce checks that planned batches cover every original row
// exactly once.
func TestPlannedBatchesRetainEachRowExactlyOnce(t *testing.T) {
	var spans []stepSpan
	var rows []review.Line
	for i := range maxBatchSteps*2 + 1 {
		rows = append(rows, review.Line{Kind: "+", New: i*2 + 1, Text: "open"}, review.Line{Kind: "+", New: i*2 + 2, Text: "source"})
		spans = append(spans, stepSpan{first: i*2 + 1, end: i*2 + 2})
	}
	parts := plannedParts(part{lines: rows}, spans, stepLoad{{count: maxBatchSteps - 1}})
	if len(parts) != 3 || len(parts[0].steps) != 1 {
		t.Fatalf("unexpected split: %d parts", len(parts))
	}
	var got []review.Line
	for _, p := range parts {
		for _, s := range p.steps {
			if p.lines[s.first].Text != "source" || s.end != s.first+1 {
				t.Fatal("wrong offset")
			}
		}
		got = append(got, p.lines...)
	}
	if !slices.Equal(rows, got) {
		t.Fatal("lost or duplicated patch rows")
	}
}

// TestUnproductiveDraftsStopEvenIfReworded checks that rephrasing a draft without improving
// coverage stops repairs.
func TestUnproductiveDraftsStopEvenIfReworded(t *testing.T) {
	lines := []review.Line{{Kind: "+", Text: "work()"}}
	a := newCoverageAgent([]part{{ID: 1, lines: lines}})
	for i := range 3 {
		if a.proposal(fmt.Sprintf(`{"parts":[],"note":%d}`, i)) == "" || a.stalled != (i == 2) {
			t.Fatalf("wrong stopping rule on draft %d", i+1)
		}
	}
}

// TestStepCachePolicy checks prompt caching for compact step requests.
func TestStepCachePolicy(t *testing.T) {
	c := testClient(t, "", "gpt-6.2-sol")
	c.steps = 2
	r := responseRequest{Instructions: namingPrompt}
	c.startResponses(&r, "short")
	if len(r.Input) != 2 || r.CacheOptions["mode"] != "explicit" || bytes.Contains(r.Input[0], []byte("prompt_cache_breakpoint")) {
		t.Fatal("short one-off request should avoid cache writes")
	}
	for _, prompt := range []string{stepPrompt, namingPrompt, prosePrompt} {
		r = responseRequest{Instructions: prompt}
		c.startResponses(&r, "source")
		want, _ := json.Marshal(prompt)
		if len(prompt) > 320 || len(r.Input) != 2 || !bytes.Contains(r.Input[0], want) {
			t.Fatal("expected just the short instructions for this task")
		}
	}
	if len(briefPrompt) > 1100 {
		t.Fatal("numbered diff instructions grew too long")
	}
}
