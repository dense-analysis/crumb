package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"
	"github.com/odvcencio/gotreesitter/grammars"
)

// TestReferenceFolds checks that the agent can represent each target without a live provider.
func TestReferenceFolds(t *testing.T) {
	paths, err := filepath.Glob("../../examples/languages/*.crumb.diff")
	if err != nil || len(paths) < 21 {
		t.Fatalf("incomplete language suite: %v", err)
	}
	for _, path := range append(paths, "../../examples/ground-truth/b-steps.crumb.diff") {
		t.Run(filepath.Base(path), func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			want, patch, err := review.ReadArtifact(data, path)
			if err != nil {
				t.Fatal(err)
			}
			files, err := review.ParseDiff(patch)
			if err != nil {
				t.Fatal(err)
			}

			prepareReferenceGrammars(t, files)
			server := referenceServer(t, want)
			defer server.Close()
			client := testClient(t, server.URL, "replay")
			notice, err := summarize(t.Context(), client, files)
			if err != nil {
				t.Fatal(err)
			}
			checkReference(t, path, want, files, notice, client.usage.Turns)
		})
	}
}

// prepareReferenceGrammars builds parser tables before the race detector can exhaust a fragment's deadline.
func prepareReferenceGrammars(t *testing.T, files []review.File) {
	t.Helper()
	for _, file := range files {
		entry := grammars.DetectLanguage(file.Name())
		if entry == nil {
			continue
		}
		tree, err := entry.ParseStrict(t.Context(), nil)
		if tree != nil {
			tree.Release()
		}
		if err != nil {
			t.Fatalf("prepare %s grammar: %v", entry.Name, err)
		}
	}
}

// referenceServer replays the reference folds in the format requested by the planner.
func referenceServer(t *testing.T, want review.Review) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var parts []part
		req, ok := readInitialChat(t, r, &parts)
		if !ok {
			http.Error(w, "invalid request", 400)
			return
		}
		var planned []stepFile
		if json.Unmarshal([]byte(req.Messages[1].Content), &planned) == nil && len(planned) > 0 && len(planned[0].Steps) > 0 {
			writeChatJSON(w, referenceSteps(t, want, planned))
			return
		}
		writeChatJSON(w, referenceParts(want, parts))
	}))
}

// referenceSteps matches each planned operation to its source text in the reference.
func referenceSteps(t *testing.T, want review.Review, planned []stepFile) map[string]string {
	answers := make(map[string]string)
	for _, file := range planned {
		for _, step := range file.Steps {
			id := strconv.Itoa(step.ID)
			answers[id] = referenceAnswer(want, file.Path, step.Source)
			if answers[id] == "" {
				t.Logf("no matching reference for %s: %.80q", file.Path, step.Source)
			}
		}
	}
	return answers
}

// referenceAnswer returns the expected preview for an operation or an explicit keep.
func referenceAnswer(want review.Review, path, source string) string {
	for _, f := range want.Files {
		if f.Path() != path {
			continue
		}
		for _, b := range f.Hunks[0].Blocks {
			var lines []string
			for _, row := range b.Lines {
				lines = append(lines, row.Text)
			}
			if strings.Trim(strings.Join(lines, "\n"), "\n") == strings.Trim(source, "\n") {
				return b.Brief + b.Replacement
			}
		}
	}
	return ""
}

// referenceParts splits each reference file at the requested window boundaries.
func referenceParts(want review.Review, parts []part) completion {
	var result completion
	for _, f := range want.Files {
		start := 0
		for _, p := range parts {
			if f.Path() != p.Path {
				continue
			}
			answer := modelPart{ID: p.ID}
			end := 0
			for _, b := range f.Hunks[0].Blocks {
				end += len(b.Lines)
				if end <= start || end-len(b.Lines) >= start+p.RowCount {
					continue
				}
				answer.Blocks = append(answer.Blocks, modelBlock{
					End:     min(end-start, p.RowCount),
					Keep:    !b.Folded(),
					Preview: b.Preview,
				})
			}
			result.Parts = append(result.Parts, answer)
			start += p.RowCount
		}
	}
	return result
}

// checkReference verifies preview content and the number of turns required to reproduce it.
func checkReference(t *testing.T, path string, want review.Review, files []review.File, notice string, turns int) {
	t.Helper()
	if filepath.Base(path) == "visual-basic.crumb.diff" && turns == 0 {
		checkUnsupportedSource(t, files[0], notice)
		return
	}
	wantTurns := 1
	if len(files) == 2 && review.IsDocumentation(files[0].Path()) != review.IsDocumentation(files[1].Path()) {
		wantTurns++
	}
	if notice != "" || turns != wantTurns {
		t.Fatalf("reference required a repair: %s", notice)
	}
	for i, f := range files {
		if !reflect.DeepEqual(referenceFolds(f), referenceFolds(want.Files[i])) {
			t.Fatalf("%s changed during replay", f.Path())
		}
	}
}

// checkUnsupportedSource verifies that unsupported code stays visible with a notice.
func checkUnsupportedSource(t *testing.T, file review.File, notice string) {
	t.Helper()
	if notice == "" {
		t.Fatal("expected notice for unsupported source")
	}
	for _, section := range file.Sections() {
		if section.IsBrief {
			t.Fatal("unsupported code was folded")
		}
	}
}

// referenceFolds keeps previews and removes blank paragraph separators for comparison.
func referenceFolds(f review.File) []review.Section {
	out := slices.DeleteFunc(f.Sections(), func(s review.Section) bool { return !s.IsBrief })
	// Paragraphs can leave a blank separator open. The words
	// and their original line numbers must still match.
	if review.IsDocumentation(f.Path()) {
		for i := range out {
			out[i].Range = ""
			for j, seg := range out[i].Segments {
				rows := seg.Lines
				for len(rows) > 0 && rows[0].Text == "" {
					rows = rows[1:]
				}
				for len(rows) > 0 && rows[len(rows)-1].Text == "" {
					rows = rows[:len(rows)-1]
				}
				out[i].Segments[j].Lines = rows
			}
		}
	}
	return out
}
