package main

import (
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
)

// detailsReviews returns the near-copy proposal, the expected review and a fresh copy of the patch.
func detailsReviews(t *testing.T) (review.Review, review.Review, []review.File) {
	t.Helper()
	load := func(path string) (review.Review, []byte) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		result, patch, err := review.ReadArtifact(data, path)
		if err != nil {
			t.Fatal(err)
		}
		return result, patch
	}

	proposed, patch := load("../crumb-eval/testdata/details-copy.crumb.diff")
	want, _ := load("../crumb-eval/testdata/details-reference.crumb.diff")
	files, err := review.ParseDiff(patch)
	if err != nil {
		t.Fatal(err)
	}
	return proposed, want, files
}

// TestCommentStrippedCopyKeepsSource checks that one turn keeps the documented type open and folds its neighbor.
func TestCommentStrippedCopyKeepsSource(t *testing.T) {
	proposed, want, files := detailsReviews(t)
	server := referenceServer(t, proposed)
	defer server.Close()
	client := testClient(t, server.URL, "replay")
	// Request numbered rows so the model can propose a fold for the entire type.
	client.contextRef = "HEAD"
	notice, err := summarize(t.Context(), client, files)
	if err != nil {
		t.Fatal(err)
	}
	if notice != "" || client.usage.Turns != 1 {
		t.Fatalf("expected one complete turn, got %d with notice %q", client.usage.Turns, notice)
	}
	got := files[0].Hunks[0].Blocks
	if !reflect.DeepEqual(got, want.Files[0].Hunks[0].Blocks) {
		t.Fatalf("expected only validTokens to fold, got %+v", got)
	}
}

// TestReuseCommentStrippedCopy reopens the saved declaration without scheduling a new model turn.
func TestReuseCommentStrippedCopy(t *testing.T) {
	previous, want, files := detailsReviews(t)
	before := slices.Clone(previous.Files[0].Hunks[0].Blocks)
	pending, reused := reuseHunks(files, previous)
	if len(pending) != 0 {
		t.Fatal("matching rows triggered another review")
	}
	reused.apply()
	if got := files[0].Hunks[0].Blocks; !reflect.DeepEqual(got, want.Files[0].Hunks[0].Blocks) {
		t.Fatalf("expected only validTokens to stay folded, got %+v", got)
	}
	if !reflect.DeepEqual(before, previous.Files[0].Hunks[0].Blocks) {
		t.Fatal("reuse modified the prior review")
	}
}

// TestReuseNearCopyInEditedHunk checks that an edit beside a near-copy sends only changed rows for review.
func TestReuseNearCopyInEditedHunk(t *testing.T) {
	previous, want, files := detailsReviews(t)
	h := &files[0].Hunks[0]
	h.Blocks[0].Lines[0].Text = "// Updated documentation."
	pending, reused := reuseHunks(files, previous)
	if len(pending) != 1 {
		t.Fatal("missing the edited function")
	}
	wantBlocks := want.Files[0].Hunks[0].Blocks
	var rows int
	for _, chunk := range reused.work(pending[0]) {
		rows += len(chunk.work.Blocks[0].Lines)
	}
	if rows != len(wantBlocks[0].Lines) {
		t.Fatalf("expected just the edited function, got %d pending rows", rows)
	}
	reused.apply()
	if len(h.Blocks) != len(wantBlocks) || !reflect.DeepEqual(h.Blocks[1:], wantBlocks[1:]) {
		t.Fatalf("wrong neighboring decisions: %+v", h.Blocks)
	}
}
