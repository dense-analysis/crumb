package viewer

import (
	"os"
	"strings"
	"testing"

	"github.com/dense-analysis/crumb/internal/review"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestExampleReviewNavigation checks navigation among files and folds in the example review.
func TestExampleReviewNavigation(t *testing.T) {
	model := exampleTerminal(t)
	press := func(key rune) {
		model.Update(tea.KeyPressMsg{Code: key, Text: string(key)})
	}
	check := func(want string) {
		t.Helper()
		if row := model.rows[model.cursor]; !row.start || !strings.Contains(row.text, want) {
			t.Fatalf("expected cursor at %q, got %+v", want, row)
		}
	}
	press(']')
	check("useDeferredSearchTerm")
	press(']')
	check("useMemoizedNameFilter")
	press('e')
	check("projects.filter")
	expanded := ansi.Strip(model.View().Content)
	if strings.Contains(expanded, "Collapse") || strings.Count(expanded, "@@ -1,5") != 1 {
		t.Fatalf("unexpected controls or hunk headers: %s", expanded)
	}
	if !strings.Contains(expanded, "useMemo(()") {
		t.Fatalf("expanded patch should be uninterrupted: %s", expanded)
	}
	press('[')
	check("useState")
	press('c')
	check("useDeferredSearchTerm")
	press(']')
	press(']')
	check("Search ignores case")
}

// TestTerminalRemovalPreview checks the sign and colour of every line in a deleted function.
func TestTerminalRemovalPreview(t *testing.T) {
	result, _, err := Read("testdata/sort-notes.crumb.diff", nil)
	if err != nil {
		t.Fatal(err)
	}
	model := newTerminalReview(result)
	model.resize(100, 40)
	model.jumpFold(true)
	ordinary, _ := (terminalRow{kind: "fold"}).colors()
	for i, want := range []string{"- func sortNotes(", "-     sortPinnedFirst", "- }"} {
		index := model.cursor + i
		row := model.rows[index]
		bg, _ := row.colors()
		if bg == "" || bg == ordinary || !strings.Contains(ansi.Strip(model.renderRow(index, 100)), want) {
			t.Errorf("expected a removal preview containing %q, got %+v", want, row)
		}
	}
	model.toggleFold()
	if row := model.rows[model.cursor]; row.kind != "-" || !strings.Contains(row.gutter, "22") {
		t.Fatalf("expected original deletion at line 22, got %+v", row)
	}
}

// TestTerminalExpandsReplacementInPlace verifies that expanding a preview shows its original rows
// at the same location.
func TestTerminalExpandsReplacementInPlace(t *testing.T) {
	patch := []byte(`diff --git a/models.py b/models.py
--- a/models.py
+++ b/models.py
@@ -1,2 +1,2 @@
 class SomeModel(models.Model):
-    name = models.TextField()
+    name = models.CharField(max_length=120)
`)
	files, err := review.ParseDiff(patch)
	if err != nil {
		t.Fatal(err)
	}
	replacement := "class SomeModel:\n    name: str"
	files[0].Hunks[0].Blocks[0].Replacement = replacement
	model := newTerminalReview(review.Review{Files: files})
	check := func(expanded bool) {
		t.Helper()
		text := ansi.Strip(model.View().Content)
		if strings.Contains(text, "models.CharField") != expanded || strings.Contains(text, "name: str") == expanded {
			t.Fatalf("unexpected terminal content: %q", text)
		}
	}
	check(false)
	model.jumpFold(true)
	i := model.cursor
	if !strings.HasSuffix(model.rows[i].gutter, "~ ") {
		t.Errorf("expected a mixed change marker, got %q", model.rows[i].gutter)
	}
	if i == 0 || model.rows[i-1].kind != "space" ||
		i+2 >= len(model.rows) || model.rows[i+2].kind != "space" {
		t.Fatal("expected a blank line on both sides of the multiline fold")
	}
	model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	check(true)
	model.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	check(false)
}

// TestReplacementWrapPreservesCode checks that wrapping a preview preserves the source
// characters.
func TestReplacementWrapPreservesCode(t *testing.T) {
	for _, code := range []string{
		`return resolveAPIKey(endpoint,"CRUMB_API_KEY","OPENAI_API_KEY")`,
		`const pattern = /a[ ]{2}b\/(?:c|d)/u`,
		`    return {"name": "a  b", "status": f"{x!r}"}`,
		`SELECT "商品名", '👩🏽‍💻é世界' FROM "商品" WHERE "状態"='公開'`,
		strings.Repeat("界👩🏽‍💻é", 20),
	} {
		for _, width := range []int{4, 17, 28} {
			var joined strings.Builder
			for rest := code; rest != ""; {
				end := wrapAt(rest, width)
				line := rest[:end]
				if end <= 0 || ansi.StringWidth(line) > width {
					t.Fatalf("invalid wrap at width %d: %q", width, line)
				}
				joined.WriteString(line)
				rest = rest[end:]
			}
			if joined.String() != code {
				t.Fatalf("wrapping changed code: %q", code)
			}
		}
	}
	if code := "match(alpha,beta,gamma)"; code[:wrapAt(code, 13)] != "match(alpha," {
		t.Fatal("expected a break after the first argument")
	}
}

// TestTerminalReflowsCollapsedRowsOnResize checks that resizing reflows previews without opening
// their folds.
func TestTerminalReflowsCollapsedRowsOnResize(t *testing.T) {
	const replacement = `return resolveAPIKey(endpoint, "CRUMB_API_KEY", "OPENAI_API_KEY")`
	const patch = `diff --git a/key.go b/key.go
--- a/key.go
+++ b/key.go
@@ -1 +1 @@
-oldKey()
+newKey()
`
	files, err := review.ParseDiff([]byte(patch))
	if err != nil {
		t.Fatal(err)
	}
	files[0].Hunks[0].Blocks[0].Replacement = replacement
	m := newTerminalReview(review.Review{Files: files})
	wideRows := len(m.rows)
	m.Update(tea.WindowSizeMsg{Width: 32, Height: 18})
	narrowRows := len(m.rows)
	if narrowRows <= wideRows {
		t.Fatal("collapsed code did not produce more rows in the narrow terminal")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if !strings.Contains(ansi.Strip(m.View().Content), "OPENAI_API_KEY") {
		t.Fatalf("panning clipped wrapped code: %s", m.View().Content)
	}
	m.cursor = narrowRows - 1
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.sections[0].open {
		t.Fatal("Enter on a continuation row did not expand its section")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 18})
	if len(m.rows) != wideRows {
		t.Fatalf("expected wide layout after resize, got %d rows", len(m.rows))
	}
}

// TestTerminalSearchAndHelp checks search navigation and the shortcut overlay.
func TestTerminalSearchAndHelp(t *testing.T) {
	m := exampleTerminal(t)
	key := func(code rune) {
		event := tea.KeyPressMsg{Code: code}
		if code >= 32 && code < 127 {
			event.Text = string(code)
		}
		if _, cmd := m.Update(event); cmd != nil {
			t.Fatalf("unexpected quit for key %d", code)
		}
	}
	key('?')
	if !strings.Contains(m.View().Content, "Keyboard shortcuts") || !strings.Contains(m.View().Content, "Find text") {
		t.Fatal(m.View().Content)
	}
	key(tea.KeyEsc)
	checkSearchCancellation(t, m, key)
	checkSearchNavigation(t, m, key)
	key('/')
	key('x')
	key('x')
	key('x')
	key(tea.KeyEnter)
	if !strings.Contains(m.View().Content, "No matches") {
		t.Fatal(m.View().Content)
	}
}

// TestTerminalMatchLocation checks match positions when the terminal layout changes.
func TestTerminalMatchLocation(t *testing.T) {
	patch := `diff --git a/a b/a
--- a/a
+++ b/a
@@ -1 +1 @@
-old
+` + strings.Repeat("界", 80) + `xyz123 xyz123
\ No newline at end of file
`
	files, err := review.ParseDiff([]byte(patch))
	if err != nil {
		t.Fatal(err)
	}
	files[0].Hunks[0].Blocks[0].Replacement = "some call\n" + strings.Repeat(" ", 10) + "myVeryLongFunctionName(arg1, arg2)"
	m := newTerminalReview(review.Review{Files: files})
	m.Update(tea.WindowSizeMsg{Width: 22, Height: 14})
	checkSourceMatches(t, m)
	m.find("LongFunctionName")
	if !m.rows[m.cursor].wrapped || m.sections[0].open || !strings.Contains(m.View().Content, "\x1b[30;103m") {
		t.Fatal(m.View().Content)
	}
	m.Update(tea.WindowSizeMsg{Width: 85, Height: 8})
	if !strings.Contains(m.View().Content, "\x1b[30;103mLongFunctionName") {
		t.Fatal(m.View().Content)
	}
	m.find("a")
	if len(m.search.matches) == 0 {
		t.Fatal("missing path or preview match")
	}
}

// exampleTerminal loads the annotated search example for navigation and search tests.
func exampleTerminal(t *testing.T) *terminalReview {
	t.Helper()
	data, err := os.ReadFile("../../cmd/crumb/testdata/search.crumb.diff")
	if err != nil {
		t.Fatal(err)
	}
	result, _, err := review.ReadArtifact(data, "")
	if err != nil {
		t.Fatal(err)
	}
	return newTerminalReview(result)
}

// checkSearchCancellation verifies that help and cancelled input preserve the selected match.
func checkSearchCancellation(t *testing.T, m *terminalReview, key func(rune)) {
	t.Helper()
	key('/')
	for _, r := range "DEFERRED.TRIM()" {
		key(r)
	}
	key(tea.KeyEnter)
	got := m.rows[m.cursor]
	if got.kind != "+" || !strings.Contains(got.text, "deferred.trim()") {
		t.Fatalf("search landed on the wrong row: %+v", got)
	}
	if !strings.Contains(m.View().Content, "\x1b[30;103mdeferred.trim()") {
		t.Fatal("search result is missing its highlight")
	}
	if len(m.search.matches) != 1 {
		t.Fatal(m.search)
	}
	at := m.cursor
	key('?')
	key('?')
	key('/')
	key('q')
	key('?')
	key(tea.KeyEsc)
	if m.cursor != at || m.search.query != "DEFERRED.TRIM()" {
		t.Fatal("help or cancelled input changed the search")
	}
}

// checkSearchNavigation checks wraparound, highlights and returning to file navigation.
func checkSearchNavigation(t *testing.T, m *terminalReview, key func(rune)) {
	t.Helper()
	key('/')
	m.Update(tea.PasteMsg{Content: "project"})
	key(tea.KeyEnter)
	if len(m.search.matches) != 11 {
		t.Fatalf("matches %#v", m.search.matches)
	}
	current := m.search.current
	key('n')
	key('N')
	if m.search.current != current {
		t.Fatal("previous match did not undo next")
	}
	for range len(m.search.matches) {
		if !strings.Contains(m.View().Content, "\x1b[30;103m") {
			t.Fatal(m.View().Content)
		}
		key('n')
	}
	if m.search.current != current {
		t.Fatal("search did not wrap")
	}
	key(tea.KeyEsc)
	key('g')
	key('n')
	if m.rows[m.cursor].text != "guide.md" {
		t.Fatal("file navigation not restored")
	}
}

// checkSourceMatches checks horizontal scrolling and newline marker matches.
func checkSourceMatches(t *testing.T, m *terminalReview) {
	t.Helper()
	m.find("xyz123")
	if m.column == 0 || !strings.Contains(ansi.Strip(m.View().Content), "xyz123") || len(m.search.matches) != 2 {
		t.Fatal(m.View().Content)
	}
	m.find("No newline")
	if m.rows[m.cursor].kind != "hunk" {
		t.Fatal(m.View().Content)
	}
}
