package main

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// TestUnstagedReview checks that both interfaces compare a partially staged file to its index entry.
func TestUnstagedReview(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "crumb")
	if out, err := exec.Command("go", "build", "-o", exe, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	git := initTestRepo(t)
	isolatePluginCache(t)
	writePluginFile(t, "guide.txt", "committed\n")
	git("add", "guide.txt")
	commitFixture(t, git)
	writePluginFile(t, "guide.txt", "indexed\n")
	writePluginFile(t, "staged.txt", "only in the index\n")
	git("add", "guide.txt", "staged.txt")
	writePluginFile(t, "guide.txt", "edited again\n")
	writePluginFile(t, "untracked.txt", "not tracked\n")
	want, err := gitOutput(t.Context(), "diff", "--unified=4", "--")
	if err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(exe, "-unstaged").Output()
	if err != nil {
		t.Fatal(err)
	}
	result, patch, err := review.ReadArtifact(out, "")
	if err != nil || result.Title != "Unstaged changes" || !bytes.Equal(patch, want) {
		t.Fatalf("unexpected unstaged review %q, patch %q, error %v", result.Title, patch, err)
	}
	checkUnstagedConflicts(t, exe)

	conn := pluginClient(t)
	input := generateInput{Source: "unstaged", Output: "changes.crumb.diff"}
	batch := pluginCall(t, conn, "generate", input, false)
	parts := []modelPart{{ID: 1, Blocks: []modelBlock{{End: 2, Keep: true}}}}
	reply := answerInput{ID: hostID(t, batch), Proposal: map[string]any{"parts": parts}}
	saved := pluginCall(t, conn, "answer", reply, false)
	checkHostReview(t, saved, input.Output, want, "")
}

// checkUnstagedConflicts checks that the CLI rejects competing diff sources.
func checkUnstagedConflicts(t *testing.T, exe string) {
	t.Helper()
	for _, args := range [][]string{
		{"-unstaged", "-staged"}, {"-unstaged", "-diff", "-"}, {"-unstaged", "HEAD"},
	} {
		out, err := exec.Command(exe, args...).CombinedOutput()
		if err == nil || !bytes.Contains(out, []byte("choose one of")) {
			t.Errorf("expected input conflict for %v, got %s (%v)", args, out, err)
		}
	}
}
