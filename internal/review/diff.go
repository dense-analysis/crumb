package review

import (
	"bytes"
	"cmp"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Status records whether unmarked changes have been reviewed, independent of notice wording.
type Status uint8

const (
	Complete Status = iota + 1
	Incomplete
)

// Review is a decoded patch with optional previews and generator metadata.
type Review struct {
	Status Status `json:"-"`                // Completion state for incremental reuse.
	Title  string `json:"title"`            // Heading shown by the viewers.
	Model  string `json:"model,omitempty"`  // Generator model ID, empty for an unannotated patch.
	Notice string `json:"notice,omitempty"` // Optional message about generation or coverage.
	Files  []File `json:"files"`            // Files in patch order, including metadata-only changes.
}

// File records the paths, metadata and hunks for one file change.
type File struct {
	OldPath string   `json:"old_path,omitempty"` // Pre-change path, empty for a new file.
	NewPath string   `json:"new_path,omitempty"` // Post-change path, empty for a deleted file.
	Header  []string `json:"header"`             // Patch header lines preceding the first hunk.
	Hunks   []Hunk   `json:"hunks"`              // Source changes in patch order.
	Added   int      `json:"added"`              // Number of inserted source rows.
	Removed int      `json:"removed"`            // Number of deleted source rows.
}

// Hunk partitions one unified diff range into review blocks.
type Hunk struct {
	Header     string  `json:"header"`          // Original range header and optional section text.
	Blocks     []Block `json:"blocks"`          // Ordered partition covering every row of the hunk.
	Group      *Group  `json:"group,omitempty"` // Shared preview starting at this hunk, if any.
	headerLine int     // Zero-based patch line index for writing annotations.
}

// Focus marks a preview that merits extra attention.
type Focus string

const (
	Security    Focus = "security"
	Performance Focus = "performance"
)

// Group starts at its owning hunk and covers Count consecutive hunks.
type Group struct {
	Count       int    `json:"count"`                 // Number of consecutive hunks covered by the preview.
	Brief       string `json:"brief"`                 // Prose summary for grouped documentation changes.
	Replacement string `json:"replacement,omitempty"` // Code standing in for the grouped hunks.
	Focus       Focus  `json:"focus,omitempty"`       // Optional review hint for the group.
}

// Segment associates a run of source rows with its hunk header.
type Segment struct {
	Header string // Hunk header to display when the range changes.
	Lines  []Line // Original diff rows in this part of a section.
}

// Section is a display unit for an open block or an expandable preview.
type Section struct {
	Label       string    // Preview text or a description of the open rows.
	Range       string    // Human-readable line range or hunk count.
	Replacement string    // Code preview for language-aware formatting.
	Focus       Focus     // Optional hint about what to inspect.
	Segments    []Segment // Source runs revealed together when the section opens.
	IsBrief     bool      // Whether the section has a collapsible preview.
}

// FoldCore removes unchanged rows from the requested edges of a fold.
func FoldCore(lines []Line, trimLeading, trimTrailing bool) []Line {
	for trimLeading && len(lines) > 0 && lines[0].Kind == Context {
		lines = lines[1:]
	}
	for trimTrailing && len(lines) > 0 && lines[len(lines)-1].Kind == Context {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// DeletionFold reports whether a range has no additions and should use the original source.
func DeletionFold(lines []Line) bool {
	for _, row := range lines {
		if row.Kind == Added {
			return false
		}
	}
	return true
}

// Indent returns the exact tabs and spaces before a source line's first token.
func Indent(text string) string {
	return text[:len(text)-len(strings.TrimLeft(text, " \t"))]
}

// FoldIndent locates the first nonblank line on the side a preview replaces.
func FoldIndent(core []Line, old bool) string {
	for _, row := range core {
		if row.OnSide(old) && strings.TrimSpace(row.Text) != "" {
			return Indent(row.Text)
		}
	}
	return ""
}

// Sections returns display sections in patch order with each hunk group represented once.
func (f File) Sections() []Section {
	var sections []Section
	for i := 0; i < len(f.Hunks); {
		h := f.Hunks[i]
		if g := h.Group; g != nil {
			s := Section{Label: cmp.Or(g.Replacement, g.Brief), Replacement: g.Replacement, Focus: g.Focus, IsBrief: true,
				Range: fmt.Sprintf("%d hunks", g.Count)}
			for _, member := range f.Hunks[i : i+g.Count] {
				for _, b := range member.Blocks {
					s.Segments = append(s.Segments, Segment{member.Header, b.Lines})
				}
			}
			sections = append(sections, s)
			i += g.Count
			continue
		}
		for _, b := range h.Blocks {
			sections = append(sections, Section{
				Label: b.Label(), Range: b.Range(), Replacement: b.Replacement, Focus: b.Focus,
				Segments: []Segment{{h.Header, b.Lines}}, IsBrief: b.Folded(),
			})
		}
		i++
	}
	return sections
}

// OpenReason distinguishes a completed review decision from a block the
// agent never reached. Zero also covers artifacts predating this field.
type OpenReason uint8

const (
	Kept OpenReason = iota + 1
	Uncovered
)

// Block holds consecutive rows and the decision about how to display them.
type Block struct {
	Open    OpenReason `json:"-"` // Reason for leaving rows visible, zero if unspecified.
	Preview            // Optional collapsed representation.
	Lines   []Line     `json:"lines"` // Original diff rows retained for expansion.
}

// Preview keeps the display text and its review hint together.
type Preview struct {
	Brief       string `json:"brief,omitempty"`       // Prose preview for a documentation change.
	Replacement string `json:"replacement,omitempty"` // Code preview shown in place of the rows.
	Focus       Focus  `json:"focus,omitempty"`       // Optional review hint associated with the preview.
}

// Folded reports whether code or prose replaces the original rows.
func (p Preview) Folded() bool {
	return p.Brief != "" || p.Replacement != ""
}

// LineKind is the leading marker of a unified diff row.
type LineKind string

const (
	Added   LineKind = "+"
	Removed LineKind = "-"
	Context LineKind = " "
)

// Line represents one source row in a unified diff.
type Line struct {
	Kind      LineKind `json:"kind"`                 // Diff marker for an addition, deletion or context row.
	Old       int      `json:"old,omitempty"`        // One-based original line number, zero for an addition.
	New       int      `json:"new,omitempty"`        // One-based resulting line number, zero for a deletion.
	Text      string   `json:"text"`                 // Source text without the leading diff marker.
	NoNewline bool     `json:"no_newline,omitempty"` // Whether a missing-final-newline marker follows this row.
}

// Changed reports whether the row adds or removes source text.
func (l Line) Changed() bool {
	return l.Kind == Added || l.Kind == Removed
}

// Number returns the source line number on the requested side, or zero for absent rows.
func (l Line) Number(old bool) int {
	if old {
		return l.Old
	}
	return l.New
}

// OnSide includes shared context with the selected side of a patch.
func (l Line) OnSide(old bool) bool {
	if old {
		return l.Kind != Added
	}
	return l.Kind != Removed
}

// Source reconstructs one side of a diff, preserving a missing final newline.
func Source(lines []Line, old bool) string {
	var text strings.Builder
	for _, row := range lines {
		if row.OnSide(old) {
			text.WriteString(row.Text)
			if !row.NoNewline {
				text.WriteByte('\n')
			}
		}
	}
	return text.String()
}

// WriteRows writes the marked source without block boundaries for content matching.
func (h Hunk) WriteRows(write func(string)) {
	for _, block := range h.Blocks {
		for _, line := range block.Lines {
			write(string(line.Kind) + line.Text + "\n")
			if line.NoNewline {
				write("\\ No newline at end of file\n")
			}
		}
	}
}

// Path returns the new path or the original path for a deleted file.
func (f File) Path() string {
	return cmp.Or(f.NewPath, f.OldPath)
}

// Name returns the filename portion of the displayed patch path.
func (f File) Name() string {
	return path.Base(f.Path())
}

// Directory returns the directory prefix including the trailing slash when present.
func (f File) Directory() string {
	if last := strings.LastIndexByte(f.Path(), '/'); last >= 0 {
		return f.Path()[:last+1]
	}
	return ""
}

// Metadata returns the file header details worth displaying alongside the source changes.
func (f File) Metadata() string {
	if len(f.Hunks) == 0 {
		return strings.Join(f.Header, "\n")
	}
	var lines []string
	for _, line := range f.Header {
		switch {
		case strings.HasPrefix(line, "old mode "), strings.HasPrefix(line, "new mode "),
			strings.HasPrefix(line, "rename "), strings.HasPrefix(line, "copy "):
			lines = append(lines, line)
		case (strings.HasPrefix(line, "new file mode ") || strings.HasPrefix(line, "deleted file mode ")) &&
			!strings.HasSuffix(line, " 100644"):
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// NewLineRange returns the first and last new line numbers, or zeros for a deletion.
func NewLineRange(lines []Line) (start, end int) {
	for _, line := range lines {
		if line.New > 0 {
			start = cmp.Or(start, line.New)
			end = line.New
		}
	}
	return start, end
}

// Range labels the block's new line range or its old range for a deletion.
func (b Block) Range() string {
	start, end := NewLineRange(b.Lines)
	prefix := "L"
	if start == 0 {
		prefix = "Old L"
		start, end = b.Lines[0].Old, b.Lines[len(b.Lines)-1].Old
	}
	if start == end {
		return fmt.Sprintf("%s%d", prefix, start)
	}
	return fmt.Sprintf("%s%d–%d", prefix, start, end)
}

// Label returns the preview text or a summary of the block's source rows.
func (b Block) Label() string {
	if b.Folded() {
		return cmp.Or(b.Replacement, b.Brief)
	}
	var added, removed int
	for _, line := range b.Lines {
		switch line.Kind {
		case Added:
			added++
		case Removed:
			removed++
		}
	}
	if added == 0 && removed == 0 {
		return fmt.Sprintf("%d %s of context", len(b.Lines), Plural(len(b.Lines), "line", "lines"))
	}
	return fmt.Sprintf("%d %s added, %d %s removed", added, Plural(added, "line", "lines"), removed, Plural(removed, "line", "lines"))
}

// Plural returns the singular form for one and the plural form for other counts.
func Plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@(?:.*)$`)

// ParseDiff parses a two-way unified patch into files with one open block per hunk.
func ParseDiff(patch Patch) ([]File, error) {
	if len(bytes.TrimSpace(patch)) == 0 {
		return []File{}, nil
	}
	raw := strings.Split(string(bytes.TrimSuffix(patch, []byte("\n"))), "\n")
	return parseFiles(raw)
}

// parseFiles reads Git or plain unified headers and their associated hunks.
func parseFiles(raw []string) ([]File, error) {
	var files []File
	var file *File
	plainFile := false
	for i := 0; i < len(raw); {
		line := strings.TrimSuffix(raw[i], "\r")
		switch {
		case isCombinedHeader(line):
			return nil, fmt.Errorf("line %d: combined diff; supply a two-way unified diff", i+1)
		case strings.HasPrefix(line, "diff --git "):
			old, new := gitHeaderPaths(strings.TrimPrefix(line, "diff --git "))
			files = append(files, File{OldPath: old, NewPath: new, Header: []string{line}, Hunks: []Hunk{}})
			file = &files[len(files)-1]
			plainFile = false
		case hasPathPair(raw[i:]):
			if file.needsNewHeader(plainFile) {
				files = append(files, File{Hunks: []Hunk{}})
				file = &files[len(files)-1]
				plainFile = true
			}
			file.setPaths(line, strings.TrimSuffix(raw[i+1], "\r"))
			i += 2
			continue
		case strings.HasPrefix(line, "@@"):
			next, err := file.addHunk(raw, i)
			if err != nil {
				return nil, err
			}
			i = next
			continue
		default:
			file.addMetadata(line)
		}
		i++
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no file headers found in unified diff")
	}
	return files, nil
}

// isCombinedHeader identifies merge formats that cannot be represented by a two-way review.
func isCombinedHeader(line string) bool {
	return strings.HasPrefix(line, "diff --cc ") || strings.HasPrefix(line, "diff --combined ") || strings.HasPrefix(line, "@@@")
}

// hasPathPair checks for adjacent old and new file headers.
func hasPathPair(lines []string) bool {
	return len(lines) >= 2 && strings.HasPrefix(lines[0], "--- ") && strings.HasPrefix(lines[1], "+++ ")
}

// needsNewHeader reports whether a path pair starts a new file or completes a Git header.
func (f *File) needsNewHeader(plain bool) bool {
	return f == nil || plain || len(f.Hunks) > 0
}

// setPaths records the unified file headers and resolves the paths on both sides.
func (f *File) setPaths(old, new string) {
	f.OldPath = patchPath(old[4:], "a/")
	f.NewPath = patchPath(new[4:], "b/")
	f.Header = append(f.Header, old, new)
}

// addMetadata records extended headers before the first hunk and applies any path changes.
func (file *File) addMetadata(line string) {
	if file == nil || len(file.Hunks) > 0 {
		return
	}
	file.Header = append(file.Header, line)
	switch {
	case strings.HasPrefix(line, "rename from "), strings.HasPrefix(line, "copy from "):
		_, name, _ := strings.Cut(line, "from ")
		file.OldPath = unquotePath(name)
	case strings.HasPrefix(line, "rename to "), strings.HasPrefix(line, "copy to "):
		_, name, _ := strings.Cut(line, "to ")
		file.NewPath = unquotePath(name)
	case strings.HasPrefix(line, "new file mode "):
		file.OldPath = ""
	case strings.HasPrefix(line, "deleted file mode "):
		file.NewPath = ""
	}
}

// addHunk attaches the next unified hunk and returns the first unread patch line.
func (file *File) addHunk(raw []string, i int) (int, error) {
	if file == nil {
		return i, fmt.Errorf("line %d: hunk has no file header", i+1)
	}
	hunk, next, err := parseHunk(raw, i, file)
	if err != nil {
		return i, err
	}
	hunk.headerLine = i
	file.Hunks = append(file.Hunks, hunk)
	return next, nil
}

// hunkRange tracks both cursors and the number of unconsumed rows on each side.
type hunkRange struct {
	old     int // Next old line number.
	oldLeft int // Old lines still required by the header.
	new     int // Next new line number.
	newLeft int // New lines still required by the header.
}

// parseHunkRange reads the four range values with default lengths of one.
func parseHunkRange(header string, i int) (hunkRange, error) {
	match := hunkHeader.FindStringSubmatch(header)
	if match == nil {
		return hunkRange{}, fmt.Errorf("line %d: invalid hunk header", i+1)
	}
	values := [4]int{0, 1, 0, 1}
	for j, value := range match[1:] {
		if value != "" {
			n, err := strconv.Atoi(value)
			if err != nil {
				return hunkRange{}, fmt.Errorf("line %d: invalid hunk range", i+1)
			}
			values[j] = n
		}
	}
	return hunkRange{values[0], values[1], values[2], values[3]}, nil
}

// consume advances the hunk cursors and records additions and deletions on the file.
func (r *hunkRange) consume(row string, file *File, i int) (Line, error) {
	line := Line{Kind: Context}
	if row != "" {
		line.Kind, line.Text = LineKind(row[:1]), row[1:]
	}
	switch line.Kind {
	case Context:
		line.Old, line.New = r.old, r.new
		r.old++
		r.oldLeft--
		r.new++
		r.newLeft--
	case Removed:
		line.Old = r.old
		r.old++
		r.oldLeft--
		file.Removed++
	case Added:
		line.New = r.new
		r.new++
		r.newLeft--
		file.Added++
	default:
		return Line{}, fmt.Errorf("line %d: invalid hunk line", i+1)
	}
	if r.oldLeft < 0 || r.newLeft < 0 {
		return Line{}, fmt.Errorf("line %d: line exceeds hunk range", i+1)
	}
	return line, nil
}

// parseHunk counts changed rows on the file and returns the hunk and next unread line index.
func parseHunk(raw []string, i int, file *File) (Hunk, int, error) {
	header := strings.TrimSuffix(raw[i], "\r")
	remaining, err := parseHunkRange(header, i)
	if err != nil {
		return Hunk{}, i, err
	}
	var lines []Line
	for i++; remaining.oldLeft > 0 || remaining.newLeft > 0; {
		if i == len(raw) {
			return Hunk{}, i, fmt.Errorf("line %d: incomplete hunk", i+1)
		}
		line, err := remaining.consume(raw[i], file, i)
		if err != nil {
			return Hunk{}, i, err
		}
		i++
		if i < len(raw) && strings.TrimSuffix(raw[i], "\r") == `\ No newline at end of file` {
			line.NoNewline = true
			i++
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return Hunk{}, i, fmt.Errorf("empty hunk %q", header)
	}
	return Hunk{Header: header, Blocks: []Block{{Lines: lines}}}, i, nil
}

// patchPath extracts a patch path without its side prefix, treating /dev/null as absent.
func patchPath(header, prefix string) string {
	name, _, _ := strings.Cut(header, "\t")
	if name == "/dev/null" {
		return ""
	}
	return strings.TrimPrefix(unquotePath(name), prefix)
}

// unquotePath decodes a quoted Git filename or returns the original text if it cannot be decoded.
func unquotePath(name string) string {
	if strings.HasPrefix(name, `"`) {
		if unquoted, err := strconv.Unquote(name); err == nil {
			return unquoted
		}
	}
	return name
}

// gitHeaderPaths extracts the old and new filenames from a Git diff header.
// Git may quote either path independently, and leaves ordinary spaces unquoted.
func gitHeaderPaths(header string) (string, string) {
	if strings.HasPrefix(header, `"`) {
		if first, err := strconv.QuotedPrefix(header); err == nil {
			old, new := gitPathPair(first, strings.TrimPrefix(header[len(first):], " "))
			return old, new
		}
	}
	if old, quoted, ok := strings.Cut(header, ` "b/`); ok {
		return gitPathPair(old, `"b/`+quoted)
	}
	for from := 0; ; {
		offset := strings.Index(header[from:], " b/")
		if offset < 0 {
			break
		}
		split := from + offset
		old, new := gitPathPair(header[:split], header[split+1:])
		if old == new {
			return old, new
		}
		from = split + 1
	}
	if old, new, ok := strings.Cut(header, " b/"); ok {
		return gitPathPair(old, "b/"+new)
	}
	return "", unquotePath(header)
}

// gitPathPair returns the original and resulting paths without Git's side prefixes.
func gitPathPair(old, new string) (string, string) {
	return strings.TrimPrefix(unquotePath(old), "a/"), strings.TrimPrefix(unquotePath(new), "b/")
}

// IsDocumentation reports whether the filename allows prose previews.
func IsDocumentation(filename string) bool {
	switch strings.ToLower(path.Ext(filename)) {
	case ".md", ".mdx", ".markdown", ".rst", ".adoc", ".txt":
		return true
	}
	switch strings.ToLower(path.Base(filename)) {
	case "readme", "changelog", "license", "copying":
		return true
	}
	return false
}
