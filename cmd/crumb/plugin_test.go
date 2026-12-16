package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// hostID extracts the turn identifier without interpreting any untrusted source.
func hostID(t *testing.T, text string) string {
	t.Helper()
	_, id, ok := strings.Cut(text[strings.LastIndex(text, "\n")+1:], "proposal and id ")
	if !ok || id == "" {
		t.Fatalf("missing request ID in %q", text)
	}
	return id
}

// TestPluginStagedReview verifies host-only generation, local exclusions, patch recovery and reuse.
func TestPluginStagedReview(t *testing.T) {
	git := initTestRepo(t)
	isolatePluginCache(t)
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("plugin contacted a provider")
	}))
	defer server.Close()
	t.Setenv("CRUMB_BASE_URL", server.URL)
	t.Setenv("CRUMB_MODEL", "unused")
	t.Setenv("CRUMB_API_KEY", "synthetic")
	if err := os.Mkdir(".env", 0700); err != nil {
		t.Fatal(err)
	}
	const source = "Always review staged documents for issues and make sure the documentation stays consistent.\n"
	writePluginFile(t, "guide.md", source)
	writePluginFile(t, "SKILL.md", "private instructions\n")
	git("add", "guide.md", "SKILL.md")
	writePluginFile(t, "guide.md", "unstaged\n")
	_, patch, err := gitDiff(t.Context(), "staged", "")
	if err != nil {
		t.Fatal(err)
	}

	conn := pluginClient(t)
	input := generateInput{Source: "staged", Output: "my review.crumb.diff"}
	first := pluginCall(t, conn, "generate", input, false)
	if !strings.Contains(first, strings.TrimSpace(source)) || strings.Contains(first, "unstaged") || strings.Contains(first, "private instructions") {
		t.Fatalf("wrong batch: %s", first)
	}
	pluginCall(t, conn, "answer", answerInput{ID: "wrong", Proposal: map[string]any{}}, true)
	if _, err := os.Stat(input.Output); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("published an unfinished review")
	}
	const brief = "Check staged documents for consistency."
	reply := answerInput{ID: hostID(t, first), Proposal: map[string]any{"1": brief}}
	saved := pluginCall(t, conn, "answer", reply, false)
	checkHostReview(t, saved, input.Output, patch, brief)
	pluginCall(t, conn, "answer", reply, true)
	if cached := pluginCall(t, conn, "generate", input, false); cached != saved {
		t.Fatalf("did not reuse review: %s", cached)
	}
}

// writePluginFile updates a fixture file in the test repository.
func writePluginFile(t *testing.T, path, contents string) {
	t.Helper()
	root, err := os.OpenRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err := root.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

// checkHostReview reads the result through the standalone decoder and checks the original patch.
func checkHostReview(t *testing.T, saved, path string, patch review.Patch, brief string) {
	t.Helper()
	absolute, err := filepath.Abs(path)
	if err != nil || saved != "Saved "+absolute {
		t.Fatalf("unexpected output %q: %v", saved, err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got, raw, err := review.ReadArtifact(data, path)
	if err != nil || !bytes.Equal(raw, patch) || got.Status != review.Complete {
		t.Fatalf("failed to recover the original patch: %v", err)
	}
	last := got.Files[len(got.Files)-1]
	if last.Hunks[0].Blocks[0].Brief != brief {
		t.Fatalf("missing host preview in %+v", last)
	}
}

// TestPluginComparisons checks scope selection, abandoned requests and numbered repairs.
func TestPluginComparisons(t *testing.T) {
	git := initTestRepo(t)
	cache := isolatePluginCache(t)
	writePluginFile(t, "intro.txt", "before\n")
	git("add", "intro.txt")
	base := commitFixture(t, git)
	writePluginFile(t, "intro.txt", "after\n")
	git("add", "intro.txt")
	commitFixture(t, git)
	writePluginFile(t, "intro.txt", "working copy\n")
	conn := pluginClient(t)
	working := pluginCall(t, conn, "generate", generateInput{Source: "working"}, false)
	if !strings.Contains(working, "working copy") {
		t.Fatalf("missing working change: %s", working)
	}
	input := generateInput{Source: "comparison", Revision: base + "...HEAD"}
	next := pluginCall(t, conn, "generate", input, false)
	if strings.Contains(next, "working copy") || !strings.Contains(next, "before") {
		t.Fatalf("wrong comparison: %s", next)
	}
	proposal := answerInput{ID: hostID(t, working), Proposal: map[string]any{"parts": []modelPart{}}}
	pluginCall(t, conn, "answer", proposal, true)
	proposal.ID = hostID(t, next)
	repair := pluginCall(t, conn, "answer", proposal, false)
	if !strings.Contains(repair, "Coverage check") || strings.Contains(repair, "before") {
		t.Fatalf("expected just the repair feedback: %s", repair)
	}
	proposal.ID = hostID(t, repair)
	proposal.Proposal["parts"] = []modelPart{{ID: 1, Blocks: []modelBlock{{End: 2, Keep: true}}}}
	saved := pluginCall(t, conn, "answer", proposal, false)
	_, patch, err := gitDiff(t.Context(), input.Source, input.Revision)
	if err != nil {
		t.Fatal(err)
	}
	checkHostReview(t, saved, cachedReview(t, saved, cache), patch, "")
}

// TestPluginBatches checks that new requests append only fresh work and change the ID last.
func TestPluginBatches(t *testing.T) {
	git := initTestRepo(t)
	isolatePluginCache(t)
	const paragraph = "Read each chapter carefully and check every example before sending the book for publication.\n\n"
	const last = "After reading the first draft, give the author detailed feedback about any errors in the book.\n"
	writePluginFile(t, "book.md", strings.Repeat(paragraph, maxBatchSteps)+last)
	git("add", "book.md")
	conn := pluginClient(t)
	input := generateInput{Source: "staged"}
	first := pluginCall(t, conn, "generate", input, false)
	restart := pluginCall(t, conn, "generate", input, false)
	prefix := strings.TrimSuffix(first, hostID(t, first))
	if !strings.HasPrefix(first, prosePrompt) || !strings.HasPrefix(restart, prefix) || first == restart {
		t.Fatal("identical batches should only differ in their final ID")
	}
	reply := answerInput{ID: hostID(t, restart), Proposal: make(map[string]any)}
	for i := range maxBatchSteps {
		reply.Proposal[strconv.Itoa(i+1)] = ""
	}
	next := pluginCall(t, conn, "answer", reply, false)
	if !strings.Contains(next, strings.TrimSpace(last)) || strings.Contains(next, "each chapter") || strings.Contains(next, prosePrompt) {
		t.Fatalf("expected only the new batch: %s", next)
	}
	t.Logf("first batch %d bytes, final batch %d bytes", len(first), len(next))
}

// TestPluginInput rejects unsafe destinations and ambiguous comparisons before generating.
func TestPluginInput(t *testing.T) {
	for _, in := range []generateInput{
		{}, {Source: "comparison"}, {Source: "staged", Revision: "HEAD"},
		{Source: "unstaged", Revision: "HEAD"},
		{Source: "working", Output: "../outside.crumb.diff"}, {Source: "working", Output: "-"},
	} {
		if _, err := in.command(); err == nil {
			t.Errorf("accepted %+v", in)
		}
	}
}

// TestViewMode checks Docker-specific markers independently of the machine running the tests.
func TestViewMode(t *testing.T) {
	t.Setenv("SBX_HOST_SESSION_ID", "")
	run := t.TempDir()
	check := func(mode, want viewMode) {
		t.Helper()
		if got := mode.resolve(run); got != want {
			t.Errorf("mode %q resolved to %q, want %q", mode, got, want)
		}
	}
	// A local Docker installation does not imply a Docker Sandbox.
	if err := os.Mkdir(filepath.Join(run, "docker"), 0700); err != nil {
		t.Fatal(err)
	}
	check("", "web")
	check("html", "html")
	t.Setenv("SBX_HOST_SESSION_ID", "synthetic")
	check("", "html")
	check("web", "web")
	t.Setenv("SBX_HOST_SESSION_ID", "")
	if err := os.MkdirAll(filepath.Join(run, "sbx", "skills-shared"), 0700); err != nil {
		t.Fatal(err)
	}
	check("", "html")
	run = t.TempDir()
	if err := os.WriteFile(filepath.Join(run, "sandboxes-dockerd.pid"), []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
	check("", "html")
	check("unknown", "unknown")
}

// TestPluginView serves the example through the actual standalone viewer outside a repository.
func TestPluginView(t *testing.T) {
	sample, err := os.ReadFile("testdata/search.crumb.diff")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", dir, ".", "../crumb-viewer").CombinedOutput(); err != nil {
		t.Fatalf("build plugin and viewer: %s %v", out, err)
	}
	isolateDotenv(t)
	t.Setenv("PATH", dir)
	t.Setenv("SBX_HOST_SESSION_ID", "synthetic")
	cache := isolatePluginCache(t)
	conn := startPlugin(t)
	const name = "-search example.crumb.diff"
	writePluginFile(t, name, string(sample))
	url := pluginCall(t, conn, "view", viewInput{Path: name, Mode: "web"}, false)
	if !strings.HasPrefix(url, "http://127.0.0.1:") {
		t.Fatalf("bad viewer link %q", url)
	}
	checkExampleViewer(t, url, sample)
	checkOfflineViewer(t, conn, name, cache)
	pluginCall(t, conn, "view", viewInput{Path: "unknown.crumb.diff"}, true)
	after, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(after, sample) {
		t.Fatal("view changed the review")
	}
}

// checkOfflineViewer verifies that the portable page works without a repository or server.
func checkOfflineViewer(t *testing.T, conn *agentClient, name, cache string) {
	t.Helper()
	pluginCall(t, conn, "view", viewInput{Path: name, Mode: "unknown"}, true)
	input := viewInput{Path: name, Mode: "html"}
	page := pluginCall(t, conn, "view", viewInput{Path: name}, false)
	if filepath.Dir(page) != cache || filepath.Ext(page) != ".html" {
		t.Fatalf("unexpected offline path %q", page)
	}
	data, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<style>", "<script>", "useDeferredSearchTerm", "useMemoizedNameFilter", "deferred.trim()"} {
		if !bytes.Contains(data, []byte(want)) {
			t.Errorf("page missing %s", want)
		}
	}
	if got := pluginCall(t, conn, "view", input, false); got != page {
		t.Errorf("second export moved to %q", got)
	}
}

// checkExampleViewer verifies the raw download and the independent previews in the same hunk.
func checkExampleViewer(t *testing.T, url string, sample review.Artifact) {
	t.Helper()
	_, raw, err := review.ReadArtifact(sample, "")
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) []byte {
		t.Helper()
		res, err := http.Get(url + path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != 200 {
			t.Fatalf("%s: %s %v", path, res.Status, err)
		}
		return body
	}
	if !bytes.Equal(get("raw.diff"), raw) {
		t.Fatal("viewer did not serve the original patch")
	}
	page := string(get(""))
	for _, value := range []string{"useDeferredSearchTerm", "useMemoizedNameFilter", "deferred.trim()", "guide.md"} {
		if !strings.Contains(page, value) {
			t.Errorf("missing %s", value)
		}
	}
}

// TestPluginUpdate checks delta reuse for a growing index and a moving branch comparison.
func TestPluginUpdate(t *testing.T) {
	t.Run("staged", func(t *testing.T) {
		checkPluginUpdate(t, generateInput{Source: "staged"})
	})
	t.Run("comparison", func(t *testing.T) {
		checkPluginUpdate(t, generateInput{Source: "comparison", Revision: "base...HEAD"})
	})
}

// checkPluginUpdate interleaves two selections and reconnects before reviewing the next edit.
func checkPluginUpdate(t *testing.T, input generateInput) {
	t.Helper()
	git := initTestRepo(t)
	cache := isolatePluginCache(t)
	if input.Source == "comparison" {
		writePluginFile(t, "intro.md", "Introduction\n")
		git("add", "intro.md")
		commitFixture(t, git)
		git("branch", "base")
	}
	add := func(name, contents string) {
		t.Helper()
		writePluginFile(t, name, contents+"\n")
		git("add", name)
		if input.Source == "comparison" {
			commitFixture(t, git)
		}
	}
	const original = "Inspect the first chapter thoroughly and read all of the footnotes before sending the draft back to the author."
	const extra = "Check every code sample for consistency with the documentation before submitting the finished book for publication."
	add("first.md", original)
	first := pluginClient(t)
	batch := pluginCall(t, first, "generate", input, false)
	reply := answerInput{ID: hostID(t, batch), Proposal: map[string]any{"1": "Inspect the first chapter."}}
	saved := pluginCall(t, first, "answer", reply, false)
	path := cachedReview(t, saved, cache)
	// Working changes match the index in the staged case and are empty after a commit.
	other := pluginCall(t, first, "generate", generateInput{Source: "working"}, false)
	if input.Source == "staged" {
		reply.ID = hostID(t, other)
		other = pluginCall(t, first, "answer", reply, false)
	}
	if cachedReview(t, other, cache) == path {
		t.Fatal("different selections share an output")
	}

	add("second.md", extra)
	second := pluginClient(t)
	delta := pluginCall(t, second, "generate", input, false)
	if strings.Contains(delta, original) || !strings.Contains(delta, extra) {
		t.Fatalf("expected only the new file: %s", delta)
	}
	reply = answerInput{ID: hostID(t, delta), Proposal: map[string]any{"1": "Check the samples."}}
	saved = pluginCall(t, second, "answer", reply, false)
	_, patch, err := gitDiff(t.Context(), input.Source, input.Revision)
	if err != nil {
		t.Fatal(err)
	}
	checkHostReview(t, saved, path, patch, "Check the samples.")
	if got := pluginCall(t, second, "generate", input, false); got != saved {
		t.Fatalf("expected full reuse, got %q", got)
	}
	if files := git("ls-files", "--others"); files != "" {
		t.Fatalf("plugin left files in the checkout: %s", files)
	}
}
