package viewer

import (
	"context"
	"fmt"
	"os"
	"strings"
	"unicode"

	"github.com/dense-analysis/crumb/internal/review"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

// terminalSection adds file identity and expansion state to a review section.
type terminalSection struct {
	file           string          // Patch path used for headings and highlighting.
	review.Section                 // Preview and source rows available to display.
	marker         review.LineKind // Gutter sign for the collapsed preview.
	open           bool            // Whether the original rows are visible.
}

// terminalRow is one screen row in the current terminal layout.
type terminalRow struct {
	line    int    // Logical source index or a negative heading or preview marker.
	offset  int    // Byte offset of this fragment in the logical text.
	indent  int    // Spaces added to indent a wrapped fragment.
	text    string // Text of this display row before styling.
	section int    // Zero-based index of the owning section.
	wrapped bool   // Whether the row wraps instead of scrolling horizontally.
	start   bool   // Whether fold navigation can land on this row.
	gutter  string // Formatted line numbers and diff marker.
	kind    string // Row category used for styling and navigation.
}

// terminalReview holds the interactive terminal viewer's layout and state.
type terminalReview struct {
	search   terminalSearch    // Active query, input and match positions.
	help     bool              // Whether the shortcut list is displayed.
	helpTop  int               // Index of the first visible help line.
	title    string            // Review heading shown in the terminal.
	notice   string            // Optional status message from the generator.
	sections []terminalSection // Logical review units in file order.
	rows     []terminalRow     // Display rows after folding and wrapping.
	cursor   int               // Index of the selected display row.
	top      int               // Index of the first row in the viewport.
	column   int               // Horizontal scroll offset in terminal cells.
	width    int               // Terminal width in cells.
	height   int               // Terminal height in rows.
}

// Terminal runs an interactive review on a TTY until the user quits or the context ends.
func Terminal(ctx context.Context, result review.Review) error {
	if !term.IsTerminal(os.Stdout.Fd()) {
		return fmt.Errorf("terminal review requires a TTY; use -html or -json for output files")
	}
	model := newTerminalReview(result)
	_, err := tea.NewProgram(model, tea.WithContext(ctx)).Run()
	return err
}

// newTerminalReview builds the initial terminal layout with previews collapsed.
func newTerminalReview(result review.Review) *terminalReview {
	m := &terminalReview{title: result.Title, notice: result.Notice, width: 80, height: 24}
	for _, file := range result.Files {
		if metadata := file.Metadata(); metadata != "" {
			lines := []review.Line{}
			for _, line := range strings.Split(metadata, "\n") {
				lines = append(lines, review.Line{Text: line})
			}
			m.sections = append(m.sections, terminalSection{
				file:   file.Path(),
				marker: previewMarker,
				Section: review.Section{
					Label: "File metadata", IsBrief: true, Segments: []review.Segment{{Lines: lines}},
				},
			})
		}
		for _, section := range inlineSections(file) {
			entry := terminalSection{file: file.Path(), Section: section, open: !section.IsBrief}
			if section.IsBrief {
				entry.marker = foldMarker(section)
				entry.Replacement = previewCode(entry.file, section.Replacement)
			}
			m.sections = append(m.sections, entry)
		}
	}
	m.rebuild(-1)
	return m
}

// rebuild rebuilds display rows and restores the cursor to the selected section if supplied.
func (m *terminalReview) rebuild(selected int) {
	m.rows = m.rows[:0]
	lastFile, lastHeader := "", ""
	for i, section := range m.sections {
		if i == 0 || section.file != lastFile {
			m.rows = append(m.rows, terminalRow{text: section.file, section: i, kind: "file", line: fileLine})
			lastFile, lastHeader = section.file, ""
		}
		m.appendHunkHeader(i, section, lastHeader)
		first := len(m.rows)
		if section.IsBrief && !section.open {
			first = m.appendPreview(i, section)
		} else {
			m.appendSource(i, section)
		}
		if i == selected {
			m.cursor = first
		}
		if len(section.Segments) > 0 {
			lastHeader = section.Segments[len(section.Segments)-1].Header
		}
	}
}

// appendHunkHeader adds a heading when the section starts a new hunk.
func (m *terminalReview) appendHunkHeader(i int, section terminalSection, previous string) {
	if len(section.Segments) == 0 {
		return
	}
	header := section.Segments[0].Header
	if header != "" && header != previous {
		m.rows = append(m.rows, terminalRow{text: header, section: i, kind: "hunk", line: headerLine})
	}
}

// appendPreview appends a collapsed section and returns the index of its first visible preview row.
func (m *terminalReview) appendPreview(i int, section terminalSection) int {
	if len(m.rows) == 0 || m.rows[len(m.rows)-1].kind != "space" {
		m.rows = append(m.rows, terminalRow{section: i, kind: "space"})
	}
	first := len(m.rows)
	offset := 0
	for _, line := range strings.Split(section.preview(), "\n") {
		line = terminalText(line)
		m.appendWrapped(line, i, offset)
		offset += len(line) + 1
	}
	m.rows[first].start = true
	m.rows = append(m.rows, terminalRow{section: i, kind: "space"})
	return first
}

// appendSource adds the original rows and marks the first row of an expanded preview for navigation.
func (m *terminalReview) appendSource(i int, section terminalSection) {
	first := section.IsBrief
	for n, line := range sourceRows(section.Section) {
		if line.Kind == headerRow || line.Kind == newlineNote {
			m.rows = append(m.rows, terminalRow{text: line.Text, section: i, kind: "hunk", line: n})
			continue
		}
		var gutter string
		if line.Kind != "" {
			gutter = m.gutter(number(line.Old), number(line.New), string(line.Kind))
		}
		m.rows = append(m.rows, terminalRow{
			text: line.Text, section: i, gutter: gutter,
			kind: string(line.Kind), start: first, line: n,
		})
		first = false
	}
}

// gutter formats line numbers and a change marker for the available terminal width.
func (m *terminalReview) gutter(old, new, marker string) string {
	if m.width < 36 {
		return marker + " "
	}
	return fmt.Sprintf("%4s %4s %s ", old, new, marker)
}

// appendWrapped appends wrapped preview rows while preserving their logical text offsets.
func (m *terminalReview) appendWrapped(text string, section, offset int) {
	marker := m.sections[section].marker
	kind := "fold"
	if marker == review.Removed {
		kind = "removal"
	}
	gutter := m.gutter("", "", string(marker))
	width := max(1, min(m.width-3-ansi.StringWidth(gutter), 96))
	leading := len(text) - len(strings.TrimLeft(text, " "))
	continuationIndent := min(leading+2, width/4)
	padding := 0
	for {
		n := wrapAt(text, width-padding)
		m.rows = append(m.rows, terminalRow{
			text: strings.Repeat(" ", padding) + text[:n], section: section, wrapped: true, gutter: gutter, kind: kind,
			line: previewLine, offset: offset, indent: padding,
		})
		offset += n
		text = text[n:]
		if text == "" {
			break
		}
		padding = continuationIndent
		gutter = strings.Repeat(" ", ansi.StringWidth(gutter))
	}
}

// wrapAt returns a byte boundary for splitting text at the requested display width.
// Prefer whitespace and list separators and fall back to grapheme boundaries.
// Every byte remains in order, including whitespace inside strings and code.
func wrapAt(text string, width int) int {
	offset, preferred, columns := 0, 0, 0
	for offset < len(text) {
		cluster, size := ansi.FirstGraphemeCluster(text[offset:], ansi.GraphemeWidth)
		if offset > 0 && columns+size > width {
			if preferred > 0 {
				return preferred
			}
			return offset
		}
		offset += len(cluster)
		columns += size
		if columns >= width/2 && (cluster == " " || cluster == "," || cluster == ";") {
			preferred = offset
		}
	}
	return offset
}

// number formats a line number or returns a blank for an absent side of the diff.
func number(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprint(n)
}

// Init starts the terminal model without scheduling a command.
func (m *terminalReview) Init() tea.Cmd { return nil }

// Update applies input and resize events and returns the updated view state and any command.
func (m *terminalReview) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
	case tea.PasteMsg:
		if m.search.editing {
			m.search.draft += terminalText(msg.Content)
		}
	case tea.KeyPressMsg:
		if cmd := m.handleKey(msg); cmd != nil {
			return m, cmd
		}
	}
	m.cursor = min(max(0, m.cursor), max(0, len(m.rows)-1))
	m.top = max(0, min(m.top, m.cursor))
	m.top = max(m.top, m.cursor-m.bodyHeight()+1)
	return m, nil
}

// resize reflows previews and keeps a selected search result in view.
func (m *terminalReview) resize(width, height int) {
	oldWidth := m.width
	m.width, m.height = max(1, width), max(1, height)
	if m.width != oldWidth && len(m.rows) > 0 {
		row := m.rows[m.cursor]
		m.rebuild(row.section)
		if _, _, active := m.search.bounds(row, terminalText(row.text)); active {
			m.showMatch()
		}
	}
}

// handleKey routes a key to the active mode and returns a quit command when requested.
func (m *terminalReview) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	switch {
	case key == "ctrl+c":
		return tea.Quit
	case m.search.editing:
		m.searchKey(msg)
	case m.help:
		m.helpKey(key)
	default:
		return m.reviewKey(key)
	}
	return nil
}

// helpKey scrolls or dismisses the keyboard shortcut overlay.
func (m *terminalReview) helpKey(key string) {
	switch key {
	case "esc", "?", "q":
		m.help = false
	case "j", "down":
		m.helpTop = max(0, min(m.helpTop+1, len(keyHelp)-m.bodyHeight()))
	case "k", "up":
		m.helpTop = max(0, m.helpTop-1)
	}
}

// reviewKey applies a review command or returns a quit command.
func (m *terminalReview) reviewKey(key string) tea.Cmd {
	switch key {
	case "?":
		m.help = true
		m.helpTop = 0
	case "/":
		m.search.editing = true
		m.search.draft = ""
	case "esc":
		return m.dismissSearch()
	case "q":
		return tea.Quit
	case "n", "N", "p":
		m.jumpMatchOrFile(key)
	case "[", "]":
		m.jumpFold(key == "]")
	case "e", "c":
		m.setAllFolds(key == "e")
	case "enter", "space":
		m.toggleFold()
	default:
		m.moveCursor(key)
	}
	return nil
}

// dismissSearch clears an active search or exits when there is no query.
func (m *terminalReview) dismissSearch() tea.Cmd {
	if m.search.query == "" {
		return tea.Quit
	}
	m.search = terminalSearch{}
	m.column = 0
	return nil
}

// moveCursor adjusts the row or horizontal scroll position before viewport bounds are applied.
func (m *terminalReview) moveCursor(key string) {
	switch key {
	case "j", "down":
		m.cursor++
	case "k", "up":
		m.cursor--
	case "pgdown", "ctrl+f":
		m.cursor += m.bodyHeight()
	case "pgup", "ctrl+b":
		m.cursor -= m.bodyHeight()
	case "home", "g":
		m.cursor = 0
	case "end", "G":
		m.cursor = len(m.rows) - 1
	case "l", "right":
		m.column += 8
	case "h", "left":
		m.column = max(0, m.column-8)
	}
}

// jumpMatchOrFile selects a search result or navigates files when there are no matches.
func (m *terminalReview) jumpMatchOrFile(key string) {
	if count := len(m.search.matches); count > 0 {
		step := 1
		if key != "n" {
			step = -1
		}
		m.search.current = (m.search.current + step + count) % count
		m.showMatch()
	} else if key != "N" {
		m.jumpFile(key == "n")
	}
}

// jumpFold moves the cursor to the adjacent fold in the requested direction.
func (m *terminalReview) jumpFold(forward bool) {
	step := 1
	if !forward {
		step = -1
	}
	for index := m.cursor + step; index >= 0 && index < len(m.rows); index += step {
		if m.rows[index].start {
			m.cursor = index
			break
		}
	}
}

// setAllFolds expands or collapses every preview while keeping the current section selected.
func (m *terminalReview) setAllFolds(open bool) {
	if len(m.rows) != 0 {
		for index := range m.sections {
			if m.sections[index].IsBrief {
				m.sections[index].open = open
			}
		}
		m.rebuild(m.rows[m.cursor].section)
	}
}

// toggleFold switches the selected section between its preview and source.
func (m *terminalReview) toggleFold() {
	if len(m.rows) > 0 {
		i := m.rows[m.cursor].section
		if m.sections[i].IsBrief {
			m.sections[i].open = !m.sections[i].open
			m.rebuild(i)
		}
	}
}

// jumpFile moves the cursor to the first row of the adjacent file in the requested direction.
func (m *terminalReview) jumpFile(forward bool) {
	if len(m.rows) == 0 {
		return
	}
	current := m.sections[m.rows[m.cursor].section].file
	if forward {
		for i := m.cursor + 1; i < len(m.rows); i++ {
			if m.sections[m.rows[i].section].file != current {
				m.cursor = i
				return
			}
		}
	} else {
		for i := m.cursor - 1; i >= 0; i-- {
			if m.sections[m.rows[i].section].file != current {
				previous := m.sections[m.rows[i].section].file
				for i > 0 && m.sections[m.rows[i-1].section].file == previous {
					i--
				}
				m.cursor = i
				return
			}
		}
	}
}

// bodyHeight returns the number of terminal rows available for the diff.
func (m *terminalReview) bodyHeight() int {
	if m.notice != "" {
		return max(1, m.height-3)
	}
	return max(1, m.height-2)
}

// terminalText expands tabs and replaces control characters before displaying source text.
func terminalText(text string) string {
	text = strings.ReplaceAll(text, "\t", "    ")
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '�'
		}
		return r
	}, text)
}

// View renders the current review viewport or the help screen.
func (m *terminalReview) View() tea.View {
	width := max(1, m.width-1)
	if m.help {
		return m.helpView(width)
	}
	visible := []string{ansi.Truncate(terminalText("CRUMB  "+m.title), width, "")}
	if m.notice != "" && m.height > 2 {
		visible = append(visible, ansi.Truncate(terminalText(m.notice), width, "…"))
	}
	for i := m.top; i < len(m.rows) && i < m.top+m.bodyHeight(); i++ {
		visible = append(visible, m.renderRow(i, width))
	}
	if len(m.rows) == 0 {
		visible = append(visible, "No changes to review")
	}
	for len(visible) < m.height-1 {
		visible = append(visible, "")
	}
	if m.height > 1 {
		visible = append(visible, ansi.Truncate(m.footer(width), width, ""))
	}
	view := tea.NewView(strings.Join(visible[:min(len(visible), m.height)], "\n"))
	view.AltScreen = true
	return view
}

// indicator keeps the disclosure or focus hint separate from the change sign.
func (section terminalSection) indicator() string {
	if section.open {
		return "▾"
	}
	if section.Focus != "" {
		return "!"
	}
	return "▸"
}

// renderRow returns a clipped terminal row with the current cursor and fold indicators.
func (m *terminalReview) renderRow(i, width int) string {
	row := m.rows[i]
	prefix := "  "
	if i == m.cursor {
		prefix = "> "
	}
	if row.start {
		prefix = prefix[:1] + m.sections[row.section].indicator()
	}
	bg, fg := row.colors()
	text := m.styleText(row, width, bg, fg)
	line := ansi.Truncate(prefix+row.gutter+text, width, "")
	if bg != "" {
		line = "\x1b[" + bg + ";" + fg + "m" + line + strings.Repeat(" ", max(0, width-ansi.StringWidth(line))) + "\x1b[0m"
	}
	return line
}

// colors returns the background and foreground ANSI codes for a display row.
func (row terminalRow) colors() (bg, fg string) {
	switch row.kind {
	case "file":
		bg, fg = "48;2;31;43;59", "1;38;2;216;230;249"
	case "hunk":
		bg, fg = "48;2;25;32;45", "38;2;155;175;202"
	case "+":
		bg, fg = "48;2;19;42;31", "38;2;215;239;221"
	case "-":
		bg, fg = "48;2;52;29;36", "38;2;247;217;221"
	case "fold":
		bg, fg = "48;2;34;31;53", "38;2;226;218;251"
	case "removal":
		bg, fg = "48;2;67;34;30", "38;2;255;223;210"
	}
	return bg, fg
}

// styleText highlights the active search match or syntax and applies horizontal scrolling.
func (m *terminalReview) styleText(row terminalRow, width int, bg, fg string) string {
	text := terminalText(row.text)
	remaining := max(1, width-2-ansi.StringWidth(row.gutter))
	start, end, highlighted := m.search.bounds(row, text)
	if highlighted {
		reset := "\x1b[0m"
		if bg != "" {
			reset = "\x1b[" + bg + ";" + fg + "m"
		}
		text = text[:start] + "\x1b[30;103m" + text[start:end] + reset + text[end:]
	} else if row.kind != "file" && row.kind != "hunk" && row.kind != "space" {
		text = terminalSyntax(m.sections[row.section].file, text, fg)
	}
	if !row.wrapped && (row.gutter != "" || highlighted) {
		text = ansi.Cut(text, m.column, m.column+remaining)
	}
	return text
}
