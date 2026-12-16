package main

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/dense-analysis/crumb/internal/compression"
	"github.com/dense-analysis/crumb/internal/review"
)

// destination records the file a pending publication may replace.
type destination struct {
	output     string      // Final path or the stdout marker.
	before     os.FileInfo // File seen at the start of generation, nil if absent.
	cached     bool        // Whether CRUMB owns and prunes this output.
	legacy     string      // Optional older cache entry for preview reuse only.
	pageSource string      // Optional source patch to retain with an HTML page.
}

// outputInfo records the destination before an update and rejects non-regular files.
func outputInfo(path string) (os.FileInfo, error) {
	if isDotenv(path) {
		return nil, errors.New("refusing to use .env as output")
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular file", path)
	}
	if err == nil && runtime.GOOS == "windows" {
		// File.Stat captures the file index before another process can replace the path.
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer func() { _ = f.Close() }()
		return f.Stat()
	}
	return info, err
}

// readOutput loads the prior decisions and remembers which file can be replaced.
func (o *destination) readOutput() (review.Review, error) {
	var err error
	o.before, err = outputInfo(o.output)
	if err == nil && o.before == nil && o.legacy != "" {
		old := destination{output: o.legacy}
		previous, _ := old.readOutput()
		return previous, nil
	}
	if err != nil || o.before == nil {
		return review.Review{}, err
	}
	data, err := os.ReadFile(o.output)
	if err != nil {
		return review.Review{}, err
	}
	previous, _, err := review.ReadArtifact(data, "")
	if err != nil && o.cached {
		// An unreadable annotation should not prevent rebuilding a disposable cache.
		return review.Review{}, nil
	}
	return previous, err
}

// writeOutput sends an encoded patch to stdout or atomically replaces a regular file.
func (o destination) writeOutput(ctx context.Context, data review.Artifact) error {
	if o.output == "-" {
		_, err := os.Stdout.Write(data)
		return err
	}
	return o.publish(ctx, func(temp *os.File) error {
		_, err := temp.Write(data)
		return err
	})
}

// publish prepares a private file before locking so other jobs can proceed during encoding.
func (o destination) publish(ctx context.Context, write func(*os.File) error) error {
	temp, err := os.CreateTemp(filepath.Dir(o.output), ".crumb-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	err = write(temp)
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return o.install(ctx, temp.Name())
}

// install checks the original destination and holds the lock through replacement and eviction.
func (o destination) install(ctx context.Context, temp string) error {
	lock, err := lockDirectory(filepath.Dir(o.output))
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()
	now, err := outputInfo(o.output)
	if err != nil {
		return err
	}
	if !sameVersion(o.before, now) {
		return fmt.Errorf("%s changed during generation, retry the review", o.output)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(temp, o.output); err != nil {
		return err
	}
	if o.cached {
		pruneAfterSave(o.output, o.pageSource)
	}
	return nil
}

// sameVersion detects replacement, creation, deletion and in-place edits during a review.
func sameVersion(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return a == b
	}
	return os.SameFile(a, b) && a.ModTime().Equal(b.ModTime()) && a.Size() == b.Size()
}

// A changed hunk can have several independent edits. Keep the original hunk
// intact for syntax and binding analysis while workers fill just the gaps.
type reusedHunks map[*review.Hunk][]hunkChunk

// hunkChunk is a contiguous run of reused or pending rows in a hunk.
type hunkChunk struct {
	offset int            // Zero-based start row in the original hunk.
	work   *review.Hunk   // Hunk to review, nil for a reused range.
	saved  []review.Block // Previously reviewed blocks retained for this range.
}

// work yields only pending chunks with their original indices so groups cannot skip cached hunks.
func (reused reusedHunks) work(file review.File) iter.Seq2[int, hunkChunk] {
	return func(yield func(int, hunkChunk) bool) {
		for i := range file.Hunks {
			h := &file.Hunks[i]
			chunks, ok := reused[h]
			if !ok {
				if !yield(i, hunkChunk{work: h}) {
					return
				}
				continue
			}
			for _, chunk := range chunks {
				if chunk.work != nil && !yield(i, chunk) {
					return
				}
			}
		}
	}
}

// Plan against the full syntax tree. Translate only complete steps into
// this chunk. A step crossing a boundary needs the numbered diff instead.
func (c hunkChunk) steps(spans []stepSpan) []stepSpan {
	end := c.offset + len(c.work.Blocks[0].Lines)
	if spans == nil {
		return nil
	}
	selected := []stepSpan{}
	for _, span := range spans {
		if span.first >= end {
			break
		}
		if span.end <= c.offset {
			continue
		}
		if span.first < c.offset || span.end > end {
			return nil
		}
		span.first -= c.offset
		span.end -= c.offset
		selected = append(selected, span)
	}
	return selected
}

// gaps counts previously uncovered rows and sections retained in the updated patch.
func (reused reusedHunks) gaps() gaps {
	var open gaps
	for _, chunks := range reused {
		for _, c := range chunks {
			for _, b := range c.saved {
				if b.Open == review.Uncovered {
					open.rows += changedRows(b.Lines)
					open.sections++
				}
			}
		}
	}
	return open
}

// apply merges saved and newly reviewed blocks back into the original hunks in row order.
func (reused reusedHunks) apply() {
	for hunk, chunks := range reused {
		lines := hunk.Blocks[0].Lines
		hunk.Blocks = nil
		for _, c := range chunks {
			if c.work != nil {
				hunk.Blocks = append(hunk.Blocks, c.work.Blocks...)
				continue
			}
			at := c.offset
			for _, block := range c.saved {
				end := at + len(block.Lines)
				block.Lines = lines[at:end]
				hunk.Blocks = append(hunk.Blocks, block)
				at = end
			}
		}
	}
}

// needsReview identifies changed rows with no recorded review decision.
func needsReview(block review.Block) bool {
	return !block.Folded() && block.Open != review.Kept && block.Open != review.Uncovered && changedRows(block.Lines) != 0
}

// sourceLine returns a row without line numbers so it can match after surrounding edits.
func sourceLine(line review.Line) review.Line {
	line.Old, line.New = 0, 0
	return line
}

// Match complete blocks in order. A unique source row anchors an unchanged
// island between edits. Verify every row, including signs and newline markers,
// and extend matches over repeated rows only when adjacent to a known match.
func matchingChunks(h, old review.Hunk, complete bool) []hunkChunk {
	rows := h.Blocks[0].Lines
	blocks := old.Blocks
	match := blockMatcher{rows: rows, complete: complete}
	offsets := match.offsets(blocks)
	match.extendBackwards(blocks, offsets)
	var chunks []hunkChunk
	at := 0
	gap := func(end int) {
		if at == end {
			return
		}
		blocks := []review.Block{{Lines: rows[at:end]}}
		c := hunkChunk{offset: at}
		if changedRows(blocks[0].Lines) == 0 {
			c.saved = blocks
		} else {
			c.work = &review.Hunk{Header: h.Header, Blocks: blocks}
		}
		chunks = append(chunks, c)
	}
	for i, pos := range offsets {
		if pos < at {
			continue
		}
		gap(pos)
		chunks = append(chunks, hunkChunk{offset: pos, saved: blocks[i : i+1]})
		at = pos + len(blocks[i].Lines)
	}
	if len(chunks) == 0 {
		return nil
	}
	gap(len(rows))
	return chunks
}

// blockMatcher matches previously reviewed blocks against the new hunk's source rows.
type blockMatcher struct {
	rows     []review.Line // Current rows including change markers and newline state.
	complete bool          // Whether unmarked open rows represent a finished review.
}

// uniquePositions indexes rows that can anchor a block after surrounding edits.
func (m blockMatcher) uniquePositions() map[review.Line]int {
	positions := make(map[review.Line]int, len(m.rows))
	for i, row := range m.rows {
		key := sourceLine(row)
		if _, exists := positions[key]; exists {
			positions[key] = -1
		} else {
			positions[key] = i
		}
	}
	return positions
}

// matches verifies the entire block, ignoring only absolute line numbers.
func (m blockMatcher) matches(b review.Block, start int) bool {
	same := func(a, b review.Line) bool { return sourceLine(a) == sourceLine(b) }
	end := start + len(b.Lines)
	return start >= 0 && end <= len(m.rows) && (m.complete || !needsReview(b)) &&
		slices.EqualFunc(b.Lines, m.rows[start:end], same)
}

// offsets finds matching blocks in order, using a unique row to resume after an edit.
func (m blockMatcher) offsets(blocks []review.Block) []int {
	positions := m.uniquePositions()
	offsets := make([]int, len(blocks))
	next := 0
	for i, b := range blocks {
		offsets[i] = -1
		start := next
		if !m.matches(b, start) {
			start = -1
			for j, line := range b.Lines {
				if pos, found := positions[sourceLine(line)]; found && pos >= 0 {
					start = pos - j
					break
				}
			}
			if start < next || !m.matches(b, start) {
				continue
			}
		}
		offsets[i] = start
		next = start + len(b.Lines)
	}
	return offsets
}

// extendBackwards recovers repeated closing braces and blank lines next to known matches.
func (m blockMatcher) extendBackwards(blocks []review.Block, offsets []int) {
	end := len(m.rows)
	for i := len(blocks) - 1; i >= 0; i-- {
		if offsets[i] >= 0 {
			end = offsets[i]
			continue
		}
		start := end - len(blocks[i].Lines)
		if m.matches(blocks[i], start) {
			offsets[i] = start
			end = start
		}
	}
}

// indexHunks maps each hunk's content to its positions in the file.
// Ignore absolute offsets, which shift after insertions earlier in a file.
// The section heading, context, signs and missing newline markers must agree.
func indexHunks(hunks []review.Hunk) map[string][]int {
	index := make(map[string][]int, len(hunks))
	for i, h := range hunks {
		_, section, _ := strings.Cut(h.Header, " @@")
		var key strings.Builder
		key.WriteString(section)
		key.WriteByte('\n')
		h.WriteRows(func(s string) { key.WriteString(s) })
		k := key.String()
		index[k] = append(index[k], i)
	}
	return index
}

// hunkAnchor identifies an edited hunk by original line and section despite new-side shifts.
func hunkAnchor(h review.Hunk) string {
	_, section, _ := strings.Cut(h.Header, " @@")
	start, _, _ := strings.Cut(strings.TrimPrefix(h.Header, "@@ -"), ",")
	start, _, _ = strings.Cut(start, " ")
	return start + " " + section
}

// hunkMatches maps old hunk positions to their counterparts in the current patch.
type hunkMatches map[int]int

// matchingHunks pairs equal occurrences in source order when their counts agree.
func matchingHunks(current, old []review.Hunk) hunkMatches {
	positions := indexHunks(current)
	matches := make(hunkMatches)
	for key, before := range indexHunks(old) {
		after := positions[key]
		if len(before) == len(after) {
			for i, pos := range before {
				matches[pos] = after[i]
			}
		}
	}
	return matches
}

// consecutive requires all hunks of a group to be present and adjacent.
func (matches hunkMatches) consecutive(i, count int) (int, bool) {
	start, ok := matches[i]
	for j := 1; ok && j < count; j++ {
		pos, found := matches[i+j]
		ok = found && pos == start+j
	}
	return start, ok
}

// matchBlocks saves the reusable ranges of an edited hunk that has no complete match.
func (reused reusedHunks) matchBlocks(current *review.Hunk, old review.Hunk, complete bool) {
	if _, used := reused[current]; used {
		return
	}
	if chunks := matchingChunks(*current, old, complete); len(chunks) > 0 {
		reused[current] = chunks
	}
}

// indexAnchors locates edited hunks by the original side of the patch.
func indexAnchors(current []review.Hunk) map[string]int {
	anchors := make(map[string]int)
	for i, h := range current {
		anchors[hunkAnchor(h)] = i
	}
	return anchors
}

// match restores matching groups and records reusable blocks for the current hunks.
func (reused reusedHunks) match(current, old []review.Hunk, complete bool) {
	matches := matchingHunks(current, old)
	anchors := indexAnchors(current)
	for i := 0; i < len(old); {
		count := 1
		if group := old[i].Group; group != nil {
			count = group.Count
		}
		start, ok := matches.consecutive(i, count)
		if count == 1 && !complete && slices.ContainsFunc(old[i].Blocks, needsReview) {
			ok = false
		}
		if ok {
			for j := range count {
				member := old[i+j]
				current[start+j].Group = member.Group
				reused[&current[start+j]] = []hunkChunk{{saved: member.Blocks}}
			}
		} else if pos, found := anchors[hunkAnchor(old[i])]; found && count == 1 {
			reused.matchBlocks(&current[pos], old[i], complete)
		}
		i += count
	}
}

// checkSavings reopens saved previews that save too little space without requesting new ones.
func (reused reusedHunks) checkSavings(file review.File) {
	for i := range file.Hunks {
		h := &file.Hunks[i]
		if g := h.Group; g != nil && g.Replacement != "" {
			reused.checkGroup(file.Path(), file.Hunks[i:i+g.Count])
			continue
		}
		chunks := reused[h]
		for j := range chunks {
			chunks[j].checkSavings(file.Path())
		}
	}
}

// checkSavings reopens near-copies without modifying the previous review's blocks.
func (c *hunkChunk) checkSavings(path string) {
	cloned := false
	for i, block := range c.saved {
		if block.Replacement == "" ||
			compression.SavesSpace(compression.SourceSize(path, block.Lines), block.Replacement) {
			continue
		}
		if !cloned {
			c.saved = slices.Clone(c.saved)
			cloned = true
		}
		c.saved[i] = review.Block{Lines: block.Lines, Open: review.Kept}
	}
}

// checkGroup reopens all members together when a saved group fails the combined size check.
func (reused reusedHunks) checkGroup(path string, members []review.Hunk) {
	size := 0
	for _, h := range members {
		size += compression.SourceSize(path, h.Blocks[0].Lines)
	}
	if compression.SavesSpace(size, members[0].Group.Replacement) {
		return
	}
	members[0].Group = nil
	for i := range members {
		h := &members[i]
		block := review.Block{Lines: h.Blocks[0].Lines, Open: review.Kept}
		reused[h] = []hunkChunk{{saved: []review.Block{block}}}
	}
}

// reuseHunks returns files needing review and a plan for restoring their unchanged blocks.
func reuseHunks(files []review.File, previous review.Review) ([]review.File, reusedHunks) {
	if len(previous.Files) == 0 {
		return files, nil
	}
	byPath := make(map[[2]string][]review.File)
	for _, f := range previous.Files {
		key := [2]string{f.OldPath, f.NewPath}
		byPath[key] = append(byPath[key], f)
	}
	reused := make(reusedHunks)
	var pending []review.File
	for _, f := range files {
		key := [2]string{f.OldPath, f.NewPath}
		if old := byPath[key]; len(old) != 0 {
			byPath[key] = old[1:]
			reused.match(f.Hunks, old[0].Hunks, previous.Status == review.Complete)
			reused.checkSavings(f)
		}
		for range reused.work(f) {
			pending = append(pending, f)
			break
		}
	}
	return pending, reused
}
