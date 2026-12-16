package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
	"github.com/dense-analysis/crumb/internal/usage"
)

// TestUpdateStagedReview verifies that regenerating a staged review reuses completed work.
func TestUpdateStagedReview(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "crumb")
	if out, err := exec.Command("go", "build", "-o", exe, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	git := initTestRepo(t)
	isolatePluginCache(t)
	stage := func(first, last string) {
		t.Helper()
		if err := os.WriteFile("guide.txt", []byte(first+"\n"+strings.Repeat("middle\n", 20)+last+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		git("add", "--", "guide.txt")
	}
	stage("old first", "old last")
	commitFixture(t, git)
	var calls atomic.Int32
	server := stagedReviewServer(t, &calls)
	defer server.Close()
	t.Setenv("CRUMB_MODEL", "example")
	t.Setenv("CRUMB_BASE_URL", server.URL)
	t.Setenv("CRUMB_API_KEY", "synthetic-test-key")
	const path = "review.crumb.diff"
	runReview := func(turns int) review.Review {
		t.Helper()
		return runStagedReview(t, exe, path, turns)
	}

	stage("new first", "new last")
	first := runReview(1)
	if first.Status != review.Complete || first.Notice == "" || first.Files[0].Hunks[0].Blocks[0].Open != review.Uncovered {
		t.Fatal("expected a recorded coverage gap")
	}
	t.Setenv("CRUMB_API_KEY", "")
	if cached := runReview(0); cached.Model != first.Model || cached.Notice != first.Notice {
		t.Fatal("lost review metadata on a cache hit")
	}
	stage("new first\nmore", "new last")
	checkFailedUpdate(t, exe, path)
	t.Setenv("CRUMB_API_KEY", "synthetic-test-key")
	next := runReview(1)
	checkUpdatedHunks(t, first, next)

	stage("old first", "old last")
	if result := runReview(0); len(result.Files) != 0 || calls.Load() != 2 {
		t.Fatal("removed hunks survived in the output or triggered a request")
	}
}

// stagedReviewServer verifies which hunks are sent on the first and subsequent reviews.
func stagedReviewServer(t *testing.T, calls *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var parts []part
		req, ok := readInitialChat(t, r, &parts)
		if !ok {
			http.Error(w, "invalid", http.StatusBadRequest)
			return
		}
		input := req.Messages[1].Content
		call := calls.Add(1)
		switch call {
		case 1:
			if len(parts) != 2 {
				t.Errorf("expected both hunks on the first call: %s", input)
			}
		case 2:
			if len(parts) != 1 || strings.Contains(input, "new last") {
				t.Errorf("expected only the first hunk on the second call: %s", input)
			}
		}
		var reply completion
		for _, p := range parts {
			b := modelBlock{End: p.RowCount, Preview: review.Preview{Brief: fmt.Sprintf("call %d part %d", call, p.ID), Focus: "performance"}}
			if call == 1 && p.ID == 1 {
				// The model completed this section without a usable fold.
				b = modelBlock{End: p.RowCount}
			}
			reply.Parts = append(reply.Parts, modelPart{ID: p.ID, Blocks: []modelBlock{b}})
		}
		writeChatJSON(w, reply)
	}))
}

// runStagedReview checks the turn count and verifies that the output preserves the staged patch.
func runStagedReview(t *testing.T, exe, path string, turns int) review.Review {
	t.Helper()
	cmd := exec.Command(exe, "-staged", "-o", path, "-usage", "-key-source", "env")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if out, err := cmd.Output(); err != nil || len(out) != 0 {
		t.Fatalf("unexpected command result %v, stdout %q, stderr %q", err, out, stderr.String())
	}
	var totals usage.Totals
	log := strings.Split(strings.TrimSpace(stderr.String()), "\n")
	if json.Unmarshal([]byte(log[len(log)-1]), &totals) != nil || totals.Turns != turns {
		t.Fatalf("expected %d model turns, got %s", turns, stderr.String())
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	result, raw, err := review.ReadArtifact(saved, "")
	if err != nil {
		t.Fatal(err)
	}
	_, want, err := loadDiff(t.Context(), "", "staged", "")
	if err != nil || !bytes.Equal(raw, want) {
		t.Fatalf("output did not recover the exact staged diff: %v", err)
	}
	return result
}

// checkFailedUpdate verifies the last artifact survives a failed update without credentials.
func checkFailedUpdate(t *testing.T, exe, path string) {
	t.Helper()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := exec.Command(exe, "-staged", "-o", path, "-key-source", "env").Run(); err == nil {
		t.Fatal("missing credentials should fail on a changed hunk")
	}
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatal("fatal error damaged the previous review")
	}
}

// checkUpdatedHunks checks that the first hunk changed and the second kept its preview at the new offset.
func checkUpdatedHunks(t *testing.T, first, next review.Review) {
	t.Helper()
	hunks := next.Files[0].Hunks
	if next.Notice != "" || len(hunks) != 2 || hunks[0].Blocks[0].Brief != "call 2 part 1" ||
		hunks[1].Blocks[0].Brief != "call 1 part 2" || hunks[1].Blocks[0].Focus != "performance" ||
		hunks[1].Blocks[0].Lines[0].New != first.Files[0].Hunks[1].Blocks[0].Lines[0].New+1 {
		t.Fatalf("wrong updated hunks: %+v", hunks)
	}
}

// TestReusedGroups checks that saved hunk groups are reused only when their members stay
// together.
func TestReusedGroups(t *testing.T) {
	const header = "--- a/doc.txt\n+++ b/doc.txt\n"
	const first = "@@ -1 +1 @@\n-a\n+b\n"
	const last = "@@ -8 +8 @@\n-c\n+d\n"
	old := review.Review{Files: parseFixture(t, header+first+last)}
	old.Files[0].Hunks[0].Group = &review.Group{Count: 2, Brief: "Both changes"}
	for _, patch := range []string{
		header + first + "@@ -5 +5 @@\n-x\n+y\n" + last,
		header + first + last + "\\ No newline at end of file\n",
		header + first,
		strings.ReplaceAll(header, "doc.txt", "other.txt") + first + last,
	} {
		pending, reused := reuseHunks(parseFixture(t, patch), old)
		if len(reused) != 0 || len(pending) != 1 {
			t.Fatalf("reused an invalidated group in %q", patch)
		}
	}
	files := parseFixture(t, header+first+last)
	pending, reused := reuseHunks(files, old)
	reused.apply()
	if len(pending) != 0 || len(reused) != 2 || files[0].Sections()[0].Label != "Both changes" {
		t.Fatal("unchanged group was not restored")
	}
}

// TestOutputSafety checks that updating a review protects existing files on failure.
func TestOutputSafety(t *testing.T) {
	dir := t.TempDir()
	if _, err := (&destination{output: filepath.Join(dir, ".env")}).readOutput(); err == nil {
		t.Fatal("accepted a reserved output path")
	}
	path := filepath.Join(dir, "review.diff")
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := (&destination{output: path}).readOutput(); err == nil {
		t.Fatal("accepted an invalid existing review")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := (destination{output: path}).writeOutput(ctx, nil); err == nil {
		t.Fatal("installed a canceled review")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "invalid" {
		t.Fatal("lost the previous file")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("did not clean up temporary output")
	}
}

// TestUpdateInsideHunk checks that an edit inside a hunk preserves unaffected decisions.
func TestUpdateInsideHunk(t *testing.T) {
	const original = "--- a/file.txt\n+++ b/file.txt\n@@ -1,3 +1,3 @@\n-a\n+first\n-b\n+middle\n-c\n+last\n"
	old := parseFixture(t, original)
	h := &old[0].Hunks[0]
	rows := h.Blocks[0].Lines
	h.Blocks = []review.Block{
		{Lines: rows[:2], Preview: review.Preview{Brief: "First."}},
		{Lines: rows[2:4], Preview: review.Preview{Brief: "Middle."}},
		{Lines: rows[4:], Preview: review.Preview{Brief: "Last."}},
	}
	patch := []byte(strings.NewReplacer("+1,3", "+1,4", "+middle", "+changed\n+more").Replace(original))
	files := parseFixture(t, string(patch))
	prior := review.Review{Status: review.Complete, Model: "demo", Files: old}
	updateOnce(t, prior, files, middleEditHandler(t))
	saved := roundTripFixture(t, review.Review{Files: files}, patch, "")
	blocks := saved.Files[0].Hunks[0].Blocks
	if len(blocks) != 3 || blocks[0].Brief != "First." || blocks[1].Brief != "Revised." || blocks[2].Brief != "Last." ||
		blocks[2].Lines[1].New != 4 {
		t.Fatalf("updated blocks: %+v", blocks)
	}
}

// TestUpdatePlannedSteps checks that planned operations can be updated independently.
func TestUpdatePlannedSteps(t *testing.T) {
	const src = `package example

func Total(items []int) int {
    total := 0
    for _, value := range items {
        total += positiveContribution(value)
    }
    return total
}

func Count(items []int) int {
    count := 0
    for _, value := range items {
        count += countContribution(value)
    }
    return count
}`
	old := parseFixture(t, addedSource("example.go", src))
	h := &old[0].Hunks[0]
	lines := h.Blocks[0].Lines
	h.Blocks = []review.Block{
		{Lines: lines[:3]},
		{Lines: lines[3:7], Preview: review.Preview{Replacement: "total := sumPositive(items)"}},
		{Lines: lines[7:11]},
		{Lines: lines[11:15], Preview: review.Preview{Replacement: "count := oldCount(items)"}},
		{Lines: lines[15:]},
	}
	patch := addedSource("example.go", strings.Replace(src, "countContribution", "updatedContribution", 1))
	files := parseFixture(t, patch)
	prior := review.Review{Status: review.Complete, Model: "demo", Files: old}
	updateOnce(t, prior, files, func(w http.ResponseWriter, r *http.Request) {
		var batch []stepFile
		if _, ok := readInitialChat(t, r, &batch); !ok {
			return
		}
		if len(batch) != 1 || len(batch[0].Steps) != 1 {
			t.Error("expected one step in one file")
			return
		}
		if !strings.Contains(batch[0].Steps[0].Source, "updatedContribution") {
			t.Error("expected just the changed step")
		}
		writeChatReply(w, `{"1":"countUpdated"}`)
	})
	blocks := files[0].Hunks[0].Blocks
	if len(blocks) != 5 || blocks[1].Replacement != "total := sumPositive(items)" ||
		strings.TrimSpace(blocks[3].Replacement) != "count := countUpdated(items)" {
		t.Fatalf("updated plan: %+v", blocks)
	}
}

// TestIncompleteReviewRetriesVisibleChanges verifies that an incomplete generation leaves visible
// changes eligible for retry.
func TestIncompleteReviewRetriesVisibleChanges(t *testing.T) {
	const patch = "--- a/doc.txt\n+++ b/doc.txt\n@@ -1,2 +1,2 @@\n-old\n+new\n-again\n+pending\n"
	old := review.Review{Files: parseFixture(t, patch)}
	if pending, reused := reuseHunks(parseFixture(t, patch), old); len(pending) != 1 || len(reused) != 0 {
		t.Fatal("a plain patch cannot cache a decision to keep all rows visible")
	}
	h := &old.Files[0].Hunks[0]
	rows := h.Blocks[0].Lines
	h.Blocks = []review.Block{{Lines: rows[:2], Preview: review.Preview{Brief: "Done."}}, {Lines: rows[2:]}}
	for _, prior := range []review.Review{
		{Status: review.Incomplete},
		{Notice: "2 changed rows remain visible in 1 section after coverage checks."},
		{},
	} {
		prior.Model, prior.Files = "example", old.Files
		saved := roundTripFixture(t, prior, []byte(patch), "")
		current := parseFixture(t, patch)
		pending, reused := reuseHunks(current, saved)
		checkUnfinishedWork(t, pending, reused, current[0])
	}
}

// TestCompleteReviewReuse checks that completion permits reuse and only marked gaps produce a notice.
func TestCompleteReviewReuse(t *testing.T) {
	patch := addedSource("guide.txt", "keep open")
	prior := review.Review{
		Status: review.Complete,
		Notice: "Custom wording",
		Files:  parseFixture(t, patch),
	}
	saved := roundTripFixture(t, prior, []byte(patch), "")
	pending, reused := reuseHunks(parseFixture(t, patch), saved)
	if len(pending) != 0 || len(reused) != 1 {
		t.Fatal("a completed review with visible rows triggered another request")
	}
	plan := reviewPlan{reused: reused}
	if err := plan.generate(t.Context(), reviewCommand{}); err != nil || plan.result.Notice != "" {
		t.Fatalf("expected no coverage notice, got %q, %v", plan.result.Notice, err)
	}
}

// TestSeparateEditsReuseInteriorBlocks checks that unchanged blocks between two edits survive
// regeneration.
func TestSeparateEditsReuseInteriorBlocks(t *testing.T) {
	original := addedSource("guide.txt", "first\nkeep open\nunchanged fold\nlast")
	old := parseFixture(t, original)
	h := &old[0].Hunks[0]
	rows := h.Blocks[0].Lines
	h.Blocks = []review.Block{
		{Lines: rows[:1], Preview: review.Preview{Brief: "Old first"}},
		{Lines: rows[1:2]},
		{Lines: rows[2:3], Preview: review.Preview{Brief: "Keep this", Focus: "security"}},
		{Lines: rows[3:]},
	}
	prior := review.Review{Model: "example", Status: review.Complete, Files: old}
	patch := []byte(addedSource("guide.txt", "new first\nextra\nkeep open\nunchanged fold\nnew last"))
	files := parseFixture(t, string(patch))
	updateOnce(t, roundTripFixture(t, prior, []byte(original), ""), files, separateEditsHandler(t))
	result := review.Review{Model: "example", Files: files}
	saved := roundTripFixture(t, result, patch, "")
	b := saved.Files[0].Hunks[0].Blocks
	if len(b) != 4 || b[0].Brief != "New first" || b[1].Lines[0].New != 3 ||
		b[2].Brief != "Keep this" || b[2].Focus != "security" || b[2].Lines[0].New != 4 || b[3].Open != review.Kept {
		t.Fatalf("incorrectly merged blocks: %+v", b)
	}
}

// TestRetryOnlyUnfinishedBlocks checks that a retry skips blocks with completed review decisions.
func TestRetryOnlyUnfinishedBlocks(t *testing.T) {
	patch := []byte(addedSource("guide.txt", "deliberate\nfailed one\nvisible gap\nfailed two\nold"))
	files, err := review.ParseDiff(patch)
	if err != nil {
		t.Fatal(err)
	}
	h := &files[0].Hunks[0]
	lines := h.Blocks[0].Lines
	h.Blocks = []review.Block{
		{Lines: lines[:1], Open: review.Kept},
		{Lines: lines[1:2]},
		{Lines: lines[2:3], Open: review.Uncovered},
		{Lines: lines[3:4]},
		{Lines: lines[4:], Preview: review.Preview{Brief: "Old"}},
	}
	var buf bytes.Buffer
	stopped := review.Review{Model: "example", Status: review.Incomplete, Notice: "Brief generation stopped.", Files: files}
	if err := review.WriteArtifact(&buf, stopped, patch); err != nil {
		t.Fatal(err)
	}
	old, raw, err := review.ReadArtifact(buf.Bytes(), "")
	if err != nil {
		t.Fatal(err)
	}
	current, err := review.ParseDiff(raw)
	if err != nil {
		t.Fatal(err)
	}
	pending, reused := reuseHunks(current, old)
	var retry []string
	for _, file := range pending {
		for _, chunk := range reused.work(file) {
			for _, line := range chunk.work.Blocks[0].Lines {
				retry = append(retry, line.Text)
			}
		}
	}
	if strings.Join(retry, ",") != "failed one,failed two" || reused.gaps() != (gaps{1, 1}) {
		t.Fatalf("wrong retry work: %v, gaps: %+v", retry, reused.gaps())
	}
}

// updateOnce applies cached decisions and checks that the remaining work takes one turn.
func updateOnce(t *testing.T, prior review.Review, files []review.File, reply http.HandlerFunc) {
	t.Helper()
	pending, reused := reuseHunks(files, prior)
	server := httptest.NewServer(reply)
	defer server.Close()
	client := testClient(t, server.URL, prior.Model)
	client.reused = reused
	if _, notice, err := summarizeFiles(t.Context(), client, pending); err != nil || notice != "" || client.usage.Turns != 1 {
		t.Fatalf("update: %q %v (%d turns)", notice, err, client.usage.Turns)
	}
	reused.apply()
}

// middleEditHandler verifies the context of the edited middle block before replying.
func middleEditHandler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var parts []part
		if _, ok := readInitialChat(t, r, &parts); !ok {
			return
		}
		if len(parts) != 1 || parts[0].Whole {
			t.Error("expected work on a single partial hunk")
			return
		}
		middle := parts[0]
		if got := strings.Join(middle.Rows, ","); got != "1 -b,2 +changed,3 +more" {
			t.Errorf("unexpected rows in middle block: %s", got)
		}
		if len(middle.Before) != 2 || len(middle.After) != 2 {
			t.Error("expected two rows of context on each side")
		}
		const reply = `{"parts":[{"id":1,"blocks":[{"end":3,"brief":"Revised."}]}]}`
		writeChatReply(w, reply)
	}
}

// separateEditsHandler checks that two edits exclude the unchanged rows between them.
func separateEditsHandler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var parts []part
		if _, ok := readInitialChat(t, r, &parts); !ok {
			return
		}
		if len(parts) != 2 || parts[0].Whole || parts[1].Whole {
			t.Error("expected two partial hunks")
			return
		}
		if got := strings.Join(parts[0].Rows, ","); got != "1 +new first,2 +extra" {
			t.Errorf("unexpected first edit: %s", got)
		}
		if got := strings.Join(parts[1].Rows, ","); got != "1 +new last" {
			t.Errorf("unexpected last edit: %s", got)
		}
		const reply = `{"parts":[
			{"id": 1, "blocks": [{"end": 2, "brief": "New first"}]},
			{"id": 2, "blocks": [{"end": 1, "keep": true}]}
		]}`
		writeChatReply(w, reply)
	}
}

// checkUnfinishedWork verifies that only the unfinished rows are eligible for retry.
func checkUnfinishedWork(t *testing.T, pending []review.File, reused reusedHunks, file review.File) {
	t.Helper()
	var work *review.Hunk
	for _, chunk := range reused.work(file) {
		work = chunk.work
	}
	if len(pending) != 1 || work == nil || len(work.Blocks[0].Lines) != 2 || work.Blocks[0].Lines[1].Text != "pending" {
		t.Fatal("failed to isolate the unfinished work")
	}
}

// checkDiffCache exercises partial reuse and input isolation outside a Git checkout.
func checkDiffCache(t *testing.T) {
	isolateDotenv(t)
	isolatePluginCache(t)
	var calls atomic.Int32
	server := stagedReviewServer(t, &calls)
	defer server.Close()
	t.Setenv("CRUMB_MODEL", "example")
	t.Setenv("CRUMB_BASE_URL", server.URL)
	t.Setenv("CRUMB_API_KEY", "synthetic-test-key")
	const file = "example.diff"
	const header = "--- a/guide.txt\n+++ b/guide.txt\n"
	const last = "@@ -22,2 +22,2 @@\n context\n-old last\n+new last\n"
	writePluginFile(t, file, header+"@@ -1 +1 @@\n-old first\n+new first\n"+last)
	first := cliReview(t, nil, "-diff", file)
	patch := header + "@@ -1 +1,2 @@\n-old first\n+new first revised\n+more\n" + strings.Replace(last, "+22", "+23", 1)
	writePluginFile(t, file, patch)
	next := cliReview(t, nil, "-diff", file)
	checkUpdatedHunks(t, first, next)
	if _, err := exec.Command("crumb", "-diff", file, "-no-cache", "-o", "copy.diff").Output(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("crumb", "-diff", "-", "-json")
	cmd.Stdin = strings.NewReader(patch)
	if _, err := cmd.Output(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CRUMB_MODEL", "")
	piped := cliReview(t, []byte(patch), "-diff", "-")
	cached := cliReview(t, nil, "-diff", "./"+file)
	if calls.Load() != 4 || piped.Files[0].Hunks[0].Blocks[0].Brief != "call 4 part 1" ||
		cached.Files[0].Hunks[0].Blocks[0].Brief != "call 2 part 1" {
		t.Fatalf("inputs shared previews or lost a cached result after %d calls", calls.Load())
	}
}
