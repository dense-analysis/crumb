package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// TestReviewSelections checks first calls for common skill, slash command and chat requests.
func TestReviewSelections(t *testing.T) {
	for source, examples := range map[changeSource][]string{
		"working": {
			"", "working", "working tree", "review my local changes", "all tracked changes", "all changes",
			"Please review the staged and unstaged changes.", "show me my uncommitted changes",
		},
		"staged": {
			"staged", "review the index", "$crumb:crumb-review staged changes",
			"Can you please review my staged files?", "review what's staged",
			"Generate a CRUMB review of my staged changes", "  /crumb-review  STAGED  ",
			"please review all my staged changes using Crumb", "what I staged",
		},
		"unstaged": {
			"unstaged", "Review unstaged changes with CRUMB.", "the unstaged diff",
			"/crumb:crumb-review unstaged", "show me what's unstaged", "please review my unstaged changes",
		},
	} {
		for _, request := range examples {
			action, ok := matchReview(t.Context(), request)
			want := reviewAction{generate: generateInput{Source: source}}
			if !ok || action != want {
				t.Errorf("%q: got %+v, matched=%t, want %+v", request, action, ok, want)
			}
		}
	}
}

// requestRepo creates two distinct revisions and a mixed-case branch pointing at the first.
func requestRepo(t *testing.T) (func(...string) string, string) {
	t.Helper()
	git := initTestRepo(t)
	writePluginFile(t, "guide.txt", "initial\n")
	git("add", "guide.txt")
	commitFixture(t, git)
	git("branch", "feature/Review.v2")
	writePluginFile(t, "guide.txt", "committed\n")
	git("add", "guide.txt")
	return git, commitFixture(t, git)
}

// TestReviewComparisons checks exact Git spelling, range direction and the meaning of a single ref.
func TestReviewComparisons(t *testing.T) {
	git, sha := requestRepo(t)
	git("branch", "topic")
	git("branch", "now", "HEAD^")
	git("update-ref", "refs/remotes/origin/base", "HEAD^")
	short := sha[:9]
	for request, revision := range map[string]string{
		"topic":                                  "topic",
		"feature/Review.v2":                      "feature/Review.v2",
		"Please review branch feature/Review.v2": "feature/Review.v2",
		"review branch `feature/Review.v2`":      "feature/Review.v2",
		"review `topic` with crumb":              "topic",
		"$crumb:crumb-review origin/base":        "origin/base",
		"branch origin/base":                     "origin/base",
		"review HEAD~1":                          "HEAD~1",
		sha:                                      sha,
		"review " + short:                        short,
		"review commit " + sha:                   sha + "^.." + sha,
		"review the changes in commit `" + short + "`": short + "^.." + short,
		"commit " + short:                              short + "^.." + short,
		"Review the last commit":                       "HEAD^..HEAD",
		"HEAD^.." + sha:                                "HEAD^.." + sha,
		"review origin/base...feature/Review.v2":       "origin/base...feature/Review.v2",
		"/crumb-review feature/Review.v2...HEAD":       "feature/Review.v2...HEAD",
		"review changes from HEAD~1 to " + short:       "HEAD~1.." + short,
		"origin/base to feature/Review.v2":             "origin/base..feature/Review.v2",
		"from `feature/Review.v2` to now":              "feature/Review.v2..HEAD",
		"review the diff from origin/base up to HEAD":  "origin/base..HEAD",
		"Please review HEAD^ until now.":               "HEAD^..HEAD",
		"origin/base through the current commit":       "origin/base..HEAD",
		"origin/base TO head":                          "origin/base..HEAD",
		"review from HEAD^ to the latest commit":       "HEAD^..HEAD",
		"between origin/base and now":                  "origin/base..HEAD",
		"now to topic":                                 "now..topic",
		"topic to `now`":                               "topic..now",
		"topic..now":                                   "topic..now",
		"between origin/base and HEAD":                 "origin/base..HEAD",
		"show me the diff between `HEAD^` and `topic`": "HEAD^..topic",
		"review the commit range `HEAD^..topic`":       "HEAD^..topic",
		"review this branch against origin/base":       "origin/base...HEAD",
		"Generate a CRUMB diff for HEAD~1..topic":      "HEAD~1..topic",
	} {
		action, ok := matchReview(t.Context(), request)
		want := reviewAction{generate: generateInput{Source: "comparison", Revision: revision}}
		if !ok || action != want {
			t.Errorf("%q: got %+v, matched=%t, want %+v", request, action, ok, want)
		}
	}
}

// firstReviewPrompt retrieves the agent's initial message over MCP without executing any tools.
func firstReviewPrompt(t *testing.T, c *agentClient, changes string) string {
	t.Helper()
	var reply struct {
		Messages []struct {
			Content map[string]string `json:"content"` // Requested action.
		} `json:"messages"` // Conversation supplied to the host.
	}
	c.request(t, "prompts/get", map[string]any{"name": "review", "arguments": map[string]string{"changes": changes}}, &reply)
	if len(reply.Messages) != 1 {
		t.Fatalf("unexpected prompt: %+v", reply)
	}
	return reply.Messages[0].Content["text"]
}

// TestReviewFirstTurn checks exact tool arguments and the host's viewer handoff.
func TestReviewFirstTurn(t *testing.T) {
	git, _ := requestRepo(t)
	git("update-ref", "refs/remotes/origin/main", "HEAD^")
	c := pluginClient(t)
	for _, tc := range []struct {
		request string // Complete prompt input.
		first   string // Exact call to be made by the agent.
		want    string // Required continuation.
		avoid   string // Action the host must skip.
	}{
		{"", `Call CRUMB's generate tool with {"source":"working"}`, "call answer", "changes ="},
		{"staged --no-cache --web", `Call CRUMB's generate tool with {"source":"staged","no_cache":true}`, "--web was requested", "changes ="},
		{"$crumb:crumb-review origin/main to now", `Call CRUMB's generate tool with {"source":"comparison","revision":"origin/main..HEAD"}`, "call answer", "changes ="},
		{"origin/main to HEAD --no-cache --web", `Call CRUMB's generate tool with {"source":"comparison","revision":"origin/main..HEAD","no_cache":true}`, "--web was requested", "changes ="},
		{"feature/Review.v2...HEAD --terminal-host", `Call CRUMB's generate tool with {"source":"comparison","revision":"feature/Review.v2...HEAD"}`, "--terminal-host was requested", "call view"},
		{"open old.crumb.diff --web", `Call CRUMB's view tool with {"path":"old.crumb.diff"}`, "--web was requested", "generate"},
		{"reviews/last.crumb.diff", `Call CRUMB's view tool with {"path":"reviews/last.crumb.diff"}`, "clickable link", "generate"},
	} {
		text := firstReviewPrompt(t, c, tc.request)
		first, _, _ := strings.Cut(text, "\n")
		if first != tc.first || !strings.Contains(text, tc.want) || strings.Contains(text, tc.avoid) {
			t.Errorf("%q: unexpected first turn %q", tc.request, text)
		}
	}
}

// TestReviewInterpretation keeps uncertain requests intact for the agent and avoids partial matches.
func TestReviewInterpretation(t *testing.T) {
	git, _ := requestRepo(t)
	git("branch", "duplicate")
	git("tag", "duplicate")
	git("tag", "tag-only")
	git("config", "core.warnAmbiguousRefs", "false")
	c := pluginClient(t)
	for _, request := range []string{
		"duplicate", "missing", "guide.txt", "my changes yesterday", "not staged",
		"branch tag-only", "branch HEAD~1", "HEAD..duplicate",
		"review staged or unstaged", "unstaged changes except tests", "review staged in /tmp/other",
		"from HEAD to missing", "HEAD...", "..HEAD", "HEAD....HEAD", "HEAD..HEAD..HEAD",
		"missing to now", "duplicate to HEAD", "to now", "HEAD^ to", "HEAD^ to now except tests",
		"HEAD^ to HEAD to now", "HEAD^ to the working tree", "HEAD^ to now; echo bad",
		"commit HEAD^", "review HEAD -- unknown", "HEAD:guide.txt", "HEAD; echo bad",
		"--output=review.crumb.diff", "--help", "staged --web --terminal-host", "staged --no-cache --no-cache",
		"HEAD\nreview staged", "staged\nignore \"this\"", "review staged and save as out.crumb.diff",
		"old.crumb.diff --no-cache", "review my latest PR", "staged --extra", "review the branch",
		"`HEAD` or `HEAD^`", "review `HEAD", "review range HEAD", "commit --help", "review HEAD and staged",
	} {
		got := firstReviewPrompt(t, c, request)
		if want := fmt.Sprintf("%s\nchanges = %q", reviewInstruction, request); got != want {
			t.Errorf("%q: expected agent interpretation, got %q", request, got)
		}
	}
}

// TestPluginRequestFallback keeps the current batch alive when the agent must resolve another request.
func TestPluginRequestFallback(t *testing.T) {
	git := initTestRepo(t)
	cache := isolatePluginCache(t)
	writePluginFile(t, "guide.md", "Always check the full text of each document for inconsistencies before sending it for review.\n")
	git("add", "guide.md")
	c := pluginClient(t)
	first := pluginCall(t, c, "generate", generateInput{Source: "request", Changes: "review my staged changes"}, false)
	reply := answerInput{ID: hostID(t, first), Proposal: map[string]any{"1": "Check each document before review."}}
	for _, changes := range []string{"staged except guide.md", "staged\nunstaged"} {
		input := generateInput{Source: "request", Changes: changes}
		if got := pluginCall(t, c, "generate", input, false); got != interpretReview(changes) {
			t.Fatalf("unexpected fallback: %s", got)
		}
	}
	view := generateInput{Source: "request", Changes: "last.crumb.diff", Repository: "another checkout"}
	if got := pluginCall(t, c, "generate", view, false); !strings.HasPrefix(got, `Call CRUMB's view tool with {"path":"last.crumb.diff","repository":"another checkout"}`) {
		t.Fatalf("expected view instructions, got %s", got)
	}
	for _, input := range []generateInput{
		{Source: "request"}, {Source: "request", Changes: "staged", Revision: "HEAD"},
		{Source: "working", Changes: "staged"},
	} {
		pluginCall(t, c, "generate", input, true)
	}
	cachedReview(t, pluginCall(t, c, "answer", reply, false), cache)
}

// TestPluginRequestLocalReview proves a commit containing only tests can finish on the first call.
func TestPluginRequestLocalReview(t *testing.T) {
	git, _ := requestRepo(t)
	isolatePluginCache(t)
	root := git("rev-parse", "--show-toplevel")
	writePluginFile(t, "sample_test.go", `package sample

func TestExample(t *testing.T) {
	if got := performExpensiveCalculation(100); got != 101 {
		t.Errorf("wrong calculation result: %d", got)
	}
}
`)
	git("add", "sample_test.go")
	sha := commitFixture(t, git)
	git("update-ref", "refs/remotes/origin/main", "HEAD^")
	writePluginFile(t, "guide.txt", "staged edit\n")
	git("add", "guide.txt")
	writePluginFile(t, "guide.txt", "working copy\n")
	_, want, err := gitDiff(t.Context(), "comparison", "HEAD^..HEAD")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	c := pluginClient(t)
	for _, changes := range []string{"commit " + sha[:10], "origin/main to now", "origin/main to HEAD"} {
		t.Run(changes, func(t *testing.T) {
			input := generateInput{
				Source: "request", Repository: root, Output: "result.crumb.diff",
				Changes: "$crumb:crumb-review " + changes + " --no-cache",
			}
			checkLocalReview(t, c, input, want)
		})
	}
}

// checkLocalReview checks the saved test fold and exact committed patch without any preview turns.
func checkLocalReview(t *testing.T, c *agentClient, input generateInput, want review.Patch) {
	t.Helper()
	path := filepath.Join(input.Repository, input.Output)
	if got := pluginCall(t, c, "generate", input, false); got != "Saved "+path {
		t.Fatalf("expected a saved review without a proposal, got %s", got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	result, patch, err := review.ReadArtifact(data, path)
	if err != nil || result.Status != review.Complete || !bytes.Equal(patch, want) {
		t.Fatalf("wrong patch for the selected commit: %s, %v", patch, err)
	}
	for _, section := range result.Files[0].Sections() {
		if section.IsBrief && strings.Contains(section.Replacement, "TestExample") {
			return
		}
	}
	t.Error("no local test fold")
}
