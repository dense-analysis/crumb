package viewer

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Locations refer to logical lines, so opening a fold or reflowing a preview
// cannot invalidate later matches. Nonnegative numbers identify source rows.
const (
	fileLine    = -3
	headerLine  = -2
	previewLine = -1
)

// terminalMatch locates a search hit independently of wrapping and fold state.
type terminalMatch struct {
	section int // Index of the section containing the hit.
	line    int // Logical source row or a negative heading or preview marker.
	begin   int // First matching byte in the searchable text.
	end     int // Byte offset immediately after the match.
}

// terminalSearch separates the query being edited from the active results.
type terminalSearch struct {
	editing bool            // Whether keystrokes update the search prompt.
	draft   string          // Unsubmitted text in the search prompt.
	query   string          // Last submitted search text.
	matches []terminalMatch // Hits in logical review order, including hidden rows.
	current int             // Zero-based index of the selected hit.
}

// searchKey edits, submits or cancels the active search prompt.
func (m *terminalReview) searchKey(key tea.KeyPressMsg) {
	s := &m.search
	switch key.String() {
	case "esc":
		s.editing = false
	case "enter":
		m.find(s.draft)
	case "backspace", "ctrl+h":
		_, size := utf8.DecodeLastRuneInString(s.draft)
		s.draft = s.draft[:len(s.draft)-size]
	case "ctrl+u":
		s.draft = ""
	case "space":
		s.draft += " "
	default:
		s.draft += terminalText(key.Text)
	}
}

// find replaces the current results and reveals the first match at or after the cursor, wrapping
// if needed.
func (m *terminalReview) find(query string) {
	m.search = terminalSearch{query: query}
	if query == "" {
		return
	}
	pattern, err := regexp.Compile("(?i)" + regexp.QuoteMeta(query))
	if err != nil {
		return
	}
	s := &m.search
	m.collectMatches(pattern)
	if len(s.matches) == 0 {
		return
	}
	s.selectFrom(m.rows[m.cursor])
	m.showMatch()
}

// preview returns the displayed code preview or the section label.
func (s terminalSection) preview() string {
	if s.Replacement != "" {
		return s.Replacement
	}
	return s.Label
}

// showMatch adjusts folding, cursor position and scrolling to reveal the selected search hit.
func (m *terminalReview) showMatch() {
	match := m.search.matches[m.search.current]
	section := &m.sections[match.section]
	showSource := match.line >= 0
	if match.line >= previewLine && section.IsBrief && section.open != showSource {
		section.open = showSource
		m.rebuild(match.section)
	}
	m.column = 0
	for i, row := range m.rows {
		if !match.onRow(row) {
			continue
		}
		m.cursor = i
		m.top = max(0, i-m.bodyHeight()/2)
		if !row.wrapped {
			text := terminalText(row.text)
			width := max(1, m.width-3-ansi.StringWidth(row.gutter))
			if ansi.StringWidth(text[:match.end]) > width {
				m.column = max(0, ansi.StringWidth(text[:match.begin])-width/4)
			}
		}
		break
	}
}

// bounds returns the visible byte range of the current match within one display row.
func (s *terminalSearch) bounds(row terminalRow, text string) (int, int, bool) {
	if len(s.matches) == 0 || row.kind == "space" {
		return 0, 0, false
	}
	hit := s.matches[s.current]
	if hit.section != row.section || hit.line != row.line {
		return 0, 0, false
	}
	start := max(row.indent, hit.begin-row.offset+row.indent)
	end := min(len(text), hit.end-row.offset+row.indent)
	return start, end, start < end
}

// footer formats the search prompt, match status or navigation hints for the footer.
func (m *terminalReview) footer(width int) string {
	s := m.search
	if s.editing {
		return "/" + ansi.TruncateLeft(s.draft, max(0, ansi.StringWidth(s.draft)-width+2), "") + "▏"
	}
	if s.query != "" {
		if len(s.matches) == 0 {
			return "No matches  Esc Clear  /" + s.query
		}
		return fmt.Sprintf("%d/%d  n/N Next/previous  Esc Clear  /%s", s.current+1, len(s.matches), s.query)
	}
	return "/ Search  ? Help  ↑↓ Move  Enter Toggle  [] Folds  n/p Files  q Quit"
}

var keyHelp = []string{
	"↑ ↓   k j      Move one row",
	"← →   h l      Pan long lines",
	"Page Up/Down   Scroll a page (Ctrl+B/F)",
	"g / G          First / last row",
	"n / p          Next / previous file",
	"] / [          Next / previous fold",
	"Enter, Space   Open or close a fold",
	"e / c          Expand / collapse all folds",
	"/              Find text in all files",
	"Enter          Run search, ignoring case",
	"n / N          Next / previous match",
	"Esc            Cancel or clear search",
	"?              Toggle this help",
	"q, Ctrl+C      Quit review",
}

// helpView renders the visible portion of the keyboard shortcut list.
func (m *terminalReview) helpView(width int) tea.View {
	visible := []string{"CRUMB  ·  Keyboard shortcuts"}
	top := max(0, min(m.helpTop, len(keyHelp)-m.bodyHeight()))
	visible = append(visible, keyHelp[top:min(len(keyHelp), top+m.bodyHeight())]...)
	visible = append(visible, "? / Esc  Close   ↑↓ Scroll")
	for i, line := range visible {
		visible[i] = ansi.Truncate(line, width, "")
	}
	view := tea.NewView(strings.Join(visible[:min(m.height, len(visible))], "\n"))
	view.AltScreen = true
	return view
}

// selectFrom selects the first hit at or after the cursor, wrapping to the start.
func (s *terminalSearch) selectFrom(start terminalRow) {
	for i, hit := range s.matches {
		if hit.section > start.section || hit.section == start.section &&
			(hit.line > start.line || hit.line == start.line && hit.begin >= start.offset) {
			s.current = i
			break
		}
	}
}

// collectMatches searches headings, previews and source rows in display order.
func (m *terminalReview) collectMatches(pattern *regexp.Regexp) {
	lastFile, lastHeader := "", ""
	for i, section := range m.sections {
		if i == 0 || section.file != lastFile {
			m.search.addMatches(pattern, i, fileLine, section.file)
			lastFile, lastHeader = section.file, ""
		}
		if len(section.Segments) > 0 && section.Segments[0].Header != lastHeader {
			lastHeader = section.Segments[0].Header
			m.search.addMatches(pattern, i, headerLine, lastHeader)
		}
		if section.IsBrief {
			m.search.addMatches(pattern, i, previewLine, section.preview())
		}
		for n, line := range sourceRows(section.Section) {
			m.search.addMatches(pattern, i, n, line.Text)
		}
		if len(section.Segments) > 0 {
			lastHeader = section.Segments[len(section.Segments)-1].Header
		}
	}
}

// addMatches records byte offsets in the displayed text of a single logical row.
func (s *terminalSearch) addMatches(pattern *regexp.Regexp, section, line int, value string) {
	offset := 0
	for part := range strings.SplitSeq(value, "\n") {
		text := terminalText(part)
		for _, hit := range pattern.FindAllStringIndex(text, -1) {
			s.matches = append(s.matches, terminalMatch{section, line, offset + hit[0], offset + hit[1]})
		}
		offset += len(text) + 1
	}
}

// onRow reports whether this display row contains the beginning of a match.
func (match terminalMatch) onRow(row terminalRow) bool {
	if row.section != match.section || row.line != match.line || row.kind == "space" {
		return false
	}
	if row.wrapped && (match.begin < row.offset || match.begin >= row.offset+len(row.text)-row.indent) {
		return false
	}
	return true
}
