package viewer

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dense-analysis/crumb/internal/review"
)

// TestWebReviewRefresh checks cache reuse, change detection and recovery after a failed reload.
func TestWebReviewRefresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "review.diff")
	stamp := time.Unix(1700000000, 0)
	writeReviewPatch(t, path, "first", stamp)
	v := &webReview{filename: path}
	handler := reviewHandler(v)
	get := func(route string, status int) string {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", route, nil))
		if rec.Code != status {
			t.Fatalf("%s returned %d, want %d", route, rec.Code, status)
		}
		return rec.Body.String()
	}
	check := func(want string) {
		t.Helper()
		for _, route := range []string{"/", "/raw.diff", "/review.json"} {
			if !strings.Contains(get(route, 200), want+"()") {
				t.Fatalf("%s did not contain %s()", route, want)
			}
		}
	}

	check("first")
	html, raw, data := v.html, v.raw, v.json
	check("first")
	if &html[0] != &v.html[0] || &raw[0] != &v.raw[0] || &data[0] != &v.json[0] {
		t.Fatal("unchanged file was reread or rendered again")
	}

	stamp = stamp.Add(time.Minute)
	writeReviewPatch(t, path, "later", stamp)
	check("later")
	writeReviewPatch(t, path, "longer", stamp)
	check("longer")
	// Replace the file with another of identical size and modification time.
	writeReviewPatch(t, path+".tmp", "newest", stamp)
	if err := os.Rename(path+".tmp", path); err != nil {
		t.Fatal(err)
	}
	check("newest")

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	get("/", 500)
	get("/review.js", 200)
	get("/style.css", 200)
	if err := os.WriteFile(path, []byte("# CRUMB 99 invalid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	get("/", 500)
	writeReviewPatch(t, path, "restored", stamp)
	check("restored")
}

// TestWebPortReuse checks port reuse across restarts and fallback when the remembered port is
// busy.
func TestWebPortReuse(t *testing.T) {
	cache := t.TempDir()
	listen := func() net.Listener {
		t.Helper()
		listener, err := listenWeb(0, cache)
		if err != nil {
			t.Fatal(err)
		}
		return listener
	}

	first := listen()
	defer first.Close()
	port := first.Addr().(*net.TCPAddr).Port
	if listener, err := listenWeb(port, cache); err == nil {
		listener.Close()
		t.Fatal("expected an error for an explicitly requested busy port")
	}

	fallback := listen()
	addr := fallback.Addr().String()
	fallback.Close()
	if addr == first.Addr().String() {
		t.Fatal("expected a different port while the first listener is active")
	}
	restarted := listen()
	defer restarted.Close()
	if got := restarted.Addr().String(); got != addr {
		t.Fatalf("restarted on %s, want %s", got, addr)
	}
}

// TestWebPortInvalidCache verifies that an invalid cache is replaced with the newly bound port.
func TestWebPortInvalidCache(t *testing.T) {
	cache := t.TempDir()
	dir := filepath.Join(cache, "crumb")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "viewer-port")
	if err := os.WriteFile(path, []byte("invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	listener, err := listenWeb(0, cache)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port); string(data) != want {
		t.Fatalf("cached port %q, want %s", data, want)
	}
}

// TestFileTree checks that interleaved paths share folders and keep their original link targets.
func TestFileTree(t *testing.T) {
	files := []review.File{
		{NewPath: "cmd/crumb/main.go"},
		{NewPath: "README.md"},
		{OldPath: "cmd/crumb/config.go"},
		{NewPath: "cmd/crumb-eval/main.go"},
		{NewPath: "cmd/crumb/main.go"},
	}
	page := makePage(review.Review{Files: files})
	tree := page.FileTree()
	checkTreeNames(t, tree, "cmd", "README.md")
	folders := tree[0].Children
	checkTreeNames(t, folders, "crumb", "crumb-eval")
	checkTreeLinks(t, page, folders[0].Children, 0, 2, 4)
	checkTreeLinks(t, page, folders[1].Children, 3)
	checkTreeLinks(t, page, tree[1:], 1)
}

// checkTreeNames verifies the visible labels at one level of the sidebar.
func checkTreeNames(t *testing.T, entries []*treeEntry, want ...string) {
	t.Helper()
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name
	}
	if !slices.Equal(names, want) {
		t.Fatalf("tree entries %q, want %q", names, want)
	}
}

// checkTreeLinks checks each leaf against its file's position in the original patch.
func checkTreeLinks(t *testing.T, page pageData, entries []*treeEntry, indices ...int) {
	t.Helper()
	if len(entries) != len(indices) {
		t.Fatalf("got %d links, want %d", len(entries), len(indices))
	}
	for i, index := range indices {
		file := page.Files[index]
		want := treeEntry{
			Name:    file.Name(),
			Path:    file.Path(),
			Key:     page.FileIDs[index].Key,
			Current: index == 0,
		}
		if !reflect.DeepEqual(*entries[i], want) {
			t.Errorf("link %d got %+v, want %+v", i, *entries[i], want)
		}
	}
}

// TestWebFileIDs checks that file identity survives reordering while patch changes alter the
// fingerprint.
func TestWebFileIDs(t *testing.T) {
	const patch = "--- a/src/x.go\n+++ b/src/x.go\n@@ -1 +1 @@\n-old()\n+new()\n"
	files, err := review.ParseDiff([]byte(patch))
	if err != nil {
		t.Fatal(err)
	}
	file := files[0]
	original := makePage(review.Review{Files: []review.File{file}}).FileIDs[0]
	hunk := &file.Hunks[0]
	lines := hunk.Blocks[0].Lines
	hunk.Blocks = []review.Block{{Lines: lines[:1]}, {Preview: review.Preview{Replacement: "preview()"}, Lines: lines[1:]}}
	other := review.File{NewPath: "test/x.go"}
	reordered := review.Review{Files: []review.File{other, file, file}}
	ids := makePage(reordered).FileIDs
	if ids[1] != original {
		t.Fatal("moving a file or regenerating previews changed its identity")
	}
	if ids[0].Key == original.Key || ids[2].Key == original.Key {
		t.Fatal("distinct paths and repeated occurrences need separate storage keys")
	}
	var page bytes.Buffer
	if err := WriteHTML(&page, reordered); err != nil {
		t.Fatal(err)
	}
	checkFileIdentity(t, page.String(), original)
	checkFileIdentity(t, page.String(), ids[2])

	lines[1].Text = "alt()"
	changed := makePage(review.Review{Files: []review.File{file}}).FileIDs[0]
	if changed.Key != original.Key || changed.Diff == original.Diff {
		t.Fatal("editing a line should invalidate only the diff fingerprint")
	}
	lines[1].Text = "new()"
	lines[1].NoNewline = true
	if diffFingerprint(file) == original.Diff {
		t.Fatal("missing newline marker did not change the fingerprint")
	}
	other.Header = []string{"new mode 100755"}
	if diffFingerprint(other) == ids[0].Diff {
		t.Fatal("metadata-only change did not change the fingerprint")
	}
}

// TestViewerLicense checks that served and standalone pages carry the scoped HTML viewer licence.
func TestViewerLicense(t *testing.T) {
	license, err := webAssets.ReadFile("web/LICENSE")
	if err != nil {
		t.Fatal(err)
	}
	var exported bytes.Buffer
	if err := WriteHTML(&exported, review.Review{}); err != nil {
		t.Fatal(err)
	}
	served, err := (&webReview{filename: "-"}).body("/")
	if err != nil {
		t.Fatal(err)
	}
	for name, page := range map[string][]byte{"exported": exported.Bytes(), "served": served} {
		_, rest, found := bytes.Cut(page, []byte(`<template id="crumb-viewer-license">`))
		notice, _, closed := bytes.Cut(rest, []byte("</template>"))
		if !found || !closed || !bytes.Contains(notice, license) || !bytes.Contains(notice, []byte("0BSD")) {
			t.Errorf("%s page is missing the HTML viewer licence", name)
		}
	}
}

// TestWebRemovalPreview checks both browser renderings of the deleted sortNotes function.
func TestWebRemovalPreview(t *testing.T) {
	result, _, err := Read("testdata/sort-notes.crumb.diff", nil)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := WriteHTML(&out, result); err != nil {
		t.Fatal(err)
	}
	page := out.String()
	if !strings.Contains(page, `<summary class="line fold-line removal">`) ||
		!strings.Contains(page, `<span class="marker fold-marker">-</span>`) {
		t.Error("missing removal style or sign in the plain HTML preview")
	}
	rows := readSearchableRows(t, page, makePage(result).FileIDs[0])
	i := slices.IndexFunc(rows, func(row webRow) bool { return row.Count > 0 })
	if i < 0 {
		t.Fatal("missing sortNotes fold")
	}
	if row := rows[i]; row.Kind != "code removal" || row.Count != 18 || !strings.HasPrefix(row.Text, "func sortNotes(") {
		t.Fatalf("unexpected fold: %+v", row)
	}
}

// TestSearchableRows checks the searchable text and browser highlights in exported and served HTML.
func TestSearchableRows(t *testing.T) {
	const danger = "</script><script>alert(1)</script></noscript>"
	const inserted = "/*😀*/ return 3"

	result := groupedReview(danger, inserted)
	id := makePage(result).FileIDs[0]

	want := []webRow{
		{Kind: "metadata", Text: "File metadata", Count: 2},
		{Kind: "meta", Text: "old mode 100644"},
		{Kind: "meta", Text: "new mode 100755"},
		{Kind: "header", Text: "@@ -1 +1 @@"},
		{Kind: " ", Text: "context"},
		{Kind: "code focused", Text: "summarise()", Count: 4, Focus: "security"},
		{Kind: "-", Text: danger, Old: 2},
		{Kind: "header", Text: "@@ -8 +8 @@"},
		// The emoji uses two UTF-16 code units before the return keyword.
		{Kind: "+", Text: inserted, New: 8, Styles: []webStyle{{Start: 7, End: 13, Class: "kw"}}},
		{Kind: "note", Text: `\ No newline at end of file`},
		{Kind: " ", Text: "end"},
	}
	checkPage := func(t *testing.T, page string) {
		t.Helper()
		if strings.Contains(page, danger) {
			t.Error("unescaped script in page")
		}
		rows := readSearchableRows(t, page, id)
		checkSearchableRows(t, rows, want)
	}

	t.Run("exported", func(t *testing.T) {
		var out bytes.Buffer
		if err := WriteHTML(&out, result); err != nil {
			t.Fatal(err)
		}
		checkPage(t, out.String())
	})
	t.Run("served", func(t *testing.T) {
		handler := reviewHandler(&webReview{filename: "-", result: result})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
		if rec.Code != 200 {
			t.Fatalf("GET / returned %d, want 200", rec.Code)
		}
		checkPage(t, rec.Body.String())
	})
}

// groupedReview builds a searchable fold spanning two hunks and a missing newline marker.
func groupedReview(deleted, inserted string) review.Review {
	removed := review.Block{Lines: []review.Line{
		{Kind: " ", Text: "context"},
		{Kind: "-", Old: 2, Text: deleted},
	}}
	added := review.Block{Lines: []review.Line{
		{Kind: "+", New: 8, Text: inserted, NoNewline: true},
		{Kind: " ", Text: "end"},
	}}
	group := &review.Group{Count: 2, Replacement: "summarise()", Focus: "security"}
	file := review.File{
		NewPath: "review.go",
		Header:  []string{"old mode 100644", "new mode 100755"},
		Hunks: []review.Hunk{
			{Header: "@@ -1 +1 @@", Group: group, Blocks: []review.Block{removed}},
			{Header: "@@ -8 +8 @@", Blocks: []review.Block{added}},
		},
	}
	return review.Review{Files: []review.File{file}}
}

// checkSearchableRows checks every row and the required highlights in browser coordinates.
func checkSearchableRows(t *testing.T, rows, want []webRow) {
	t.Helper()
	if len(rows) != len(want) {
		t.Fatalf("got %d rows, want %d", len(rows), len(want))
	}
	for i, row := range rows {
		expected := want[i]
		for _, style := range expected.Styles {
			if !slices.Contains(row.Styles, style) {
				t.Errorf("row %d styles %v, want %v", i, row.Styles, style)
			}
		}
		row.Styles, expected.Styles = nil, nil
		if !reflect.DeepEqual(row, expected) {
			t.Errorf("row %d got %+v, want %+v", i, row, expected)
		}
	}
}

// checkFileIdentity verifies that sidebar links and saved state identify the same file.
func checkFileIdentity(t *testing.T, page string, id webFileID) {
	t.Helper()
	anchor := "file-" + id.Key
	if strings.Count(page, `href="#`+anchor+`"`) != 1 {
		t.Errorf("expected one sidebar link to #%s", anchor)
	}
	if strings.Count(page, `id="`+anchor+`"`) != 1 {
		t.Errorf("expected one file heading for #%s", anchor)
	}
	if !strings.Contains(page, `data-key="`+id.Key+`"`) {
		t.Error("missing file storage key")
	}
	if !strings.Contains(page, `data-diff="`+id.Diff+`"`) {
		t.Error("missing diff fingerprint")
	}
}

// readSearchableRows verifies file identity and decodes the browser's inert row data.
func readSearchableRows(t *testing.T, page string, id webFileID) []webRow {
	t.Helper()
	checkFileIdentity(t, page, id)
	if strings.Contains(page, `class="line insert"`) {
		t.Error("unexpected eager line markup")
	}

	_, data, ok := strings.Cut(page, `<script type="application/json">`)
	if !ok {
		t.Fatal("missing row data")
	}
	raw, _, ok := strings.Cut(data, "</script>")
	if !ok {
		t.Fatal("unterminated row data")
	}
	var rows []webRow
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

// writeReviewPatch writes a test diff with a controlled file modification time.
func writeReviewPatch(t *testing.T, name, value string, mtime time.Time) {
	const patch = "--- a/x.go\n+++ b/x.go\n@@ -1 +1 @@\n-old()\n+first()\n"
	t.Helper()
	if err := os.WriteFile(name, []byte(strings.Replace(patch, "first", value, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}
