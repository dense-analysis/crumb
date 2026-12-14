package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/dense-analysis/crumb/internal/review"
)

// filePlan combines file-wide source analysis with the position of each pending chunk.
type filePlan struct {
	file       review.File  // Original hunks and paths.
	index      int          // File position used to prevent cross-file groups.
	docs       bool         // Whether prose previews are allowed.
	planSteps  bool         // Whether to identify operations before asking the model.
	blobs      [2]string    // Optional committed source on both sides.
	syntax     *foldSyntax  // Syntax shared across hunks when both snapshots match.
	bindings   []binding    // Declarations and references in the new file.
	boundaries map[int]bool // Preferred row boundaries for numbered windows.
}

// reviewFile analyzes a file once and queues only pending chunks of its hunks.
func (lane *reviewLane) reviewFile(ctx context.Context, index int, file review.File) {
	plan := lane.planFile(ctx, index, file)
	lastHunk := -1
	var syntax *foldSyntax
	var spans []stepSpan
	for i, chunk := range lane.client.reused.work(file) {
		rows := file.Hunks[i].Blocks[0].Lines
		if i != lastHunk {
			lastHunk = i
			syntax = plan.hunkSyntax(rows)
			if plan.planSteps {
				spans = stepRanges(ctx, file.Path(), rows)
			}
		}
		p := part{
			Path:          file.Path(),
			Documentation: plan.docs,
			bindings:      plan.bindings,
			syntax:        syntax,
			hunk:          chunk.work,
			lines:         chunk.work.Blocks[0].Lines,
			fileIndex:     plan.index,
			hunkIndex:     i,
			oldPath:       file.OldPath,
		}
		if !p.canFold() {
			p.hunk.Blocks[0].Open = review.Uncovered
			lane.open.rows += changedRows(p.lines)
			lane.open.sections++
			continue
		}
		if plan.planSteps && lane.queueSteps(ctx, p, chunk, rows, spans) {
			continue
		}
		lane.queueWindows(ctx, p, chunk.offset, rows, plan.boundaries)
	}
}

// planFile chooses the source snapshots and builds the binding index for a review.
func (lane *reviewLane) planFile(ctx context.Context, index int, file review.File) filePlan {
	docs := review.IsDocumentation(file.Path())
	plan := filePlan{
		file:      file,
		index:     index,
		docs:      docs,
		planSteps: file.OldPath == "" || !docs && lane.client.contextRef == "",
	}
	if lane.client.localSyntax && !docs && file.OldPath != "" && file.NewPath != "" {
		plan.blobs = syntaxBlobs(ctx, file)
		if plan.blobs[0] != "" || plan.blobs[1] != "" {
			plan.bindings, plan.boundaries = plan.sourceForBindings()
			return plan
		}
	}
	plan.bindings, plan.boundaries = indexSource(file)
	return plan
}

// sourceForBindings saves matching syntax context and indexes the new snapshot or the patch alone.
func (plan *filePlan) sourceForBindings() ([]binding, map[int]bool) {
	file := plan.file
	plan.syntax = nil
	var sourceRows []review.Line
	for _, h := range file.Hunks {
		sourceRows = append(sourceRows, h.Blocks[0].Lines...)
	}
	fullNew := matchingSource(plan.blobs[0], sourceRows, false)
	fullOld := matchingSource(plan.blobs[1], sourceRows, true)
	if (fullNew != nil || file.NewPath == "") && (fullOld != nil || file.OldPath == "") {
		plan.syntax = &foldSyntax{path: file.Path(), lines: sourceRows, blobs: plan.blobs}
	}
	if fullNew != nil {
		return indexSnapshot(file.Path(), plan.blobs[0])
	}
	return indexSource(file)
}

// hunkSyntax falls back to the hunk's own source when full-file validation is unavailable.
func (plan filePlan) hunkSyntax(rows []review.Line) *foldSyntax {
	if plan.docs || plan.syntax != nil {
		return plan.syntax
	}
	return &foldSyntax{path: plan.file.Path(), lines: rows, blobs: plan.blobs}
}

// queueSteps schedules eligible operations and reports whether the chunk needs no numbered windows.
func (lane *reviewLane) queueSteps(ctx context.Context, p part, chunk hunkChunk, rows []review.Line, spans []stepSpan) bool {
	selected := spans
	if len(p.lines) != len(rows) {
		selected = chunk.steps(spans)
	}
	if selected != nil && len(selected) == 0 && (p.Documentation || len(spans) > 0) {
		p.hunk.Blocks[0].Open = review.Kept
		return true
	}
	var used stepLoad
	if batch := lane.batch; len(batch.parts) > 0 && batch.parts[0].Documentation == p.Documentation {
		used = batch.load
	}
	planned := plannedParts(p, selected, used)
	if len(planned) == 0 {
		return false
	}
	p.hunk.Blocks = nil
	for _, step := range planned {
		lane.queueStep(ctx, step)
	}
	return true
}

// queueStep starts a new batch when the operation changes format or exceeds the remaining budget.
func (lane *reviewLane) queueStep(ctx context.Context, p part) {
	batch := &lane.batch
	if len(batch.parts) > 0 {
		first := batch.parts[0]
		if len(first.steps) == 0 || first.Documentation != p.Documentation || batch.load.plus(p.load).full() {
			lane.flush(ctx)
		}
	}
	if lane.err != nil || ctx.Err() != nil {
		p.hunk.Blocks = append(p.hunk.Blocks, review.Block{Lines: p.lines})
		return
	}
	p.ID = len(batch.parts) + 1
	batch.parts = append(batch.parts, p)
	batch.load = batch.load.plus(p.load)
}

// queueWindows partitions a chunk into bounded numbered requests without dropping visible rows.
func (lane *reviewLane) queueWindows(ctx context.Context, p part, at int, rows []review.Line, boundaries map[int]bool) {
	if lane.batch.load != (stepLoad{}) {
		lane.flush(ctx)
	}
	p.hunk.Blocks = nil
	for lines := p.lines; len(lines) > 0; {
		n, size := windowSize(lines, len(p.Path)+len(p.hunk.Header)+64, boundaries)
		p.lines = lines[:n]
		p.ChangedRows = changedRows(p.lines)
		lane.queueWindow(ctx, p, size, at, rows)
		lines = lines[n:]
		at += n
	}
}

// windowSize returns a row count and byte estimate, preferring whole declarations.
func windowSize(lines []review.Line, size int, boundaries map[int]bool) (int, int) {
	const maxRows = 64
	n := 0
	for n < len(lines) && n < maxRows {
		cost := len(lines[n].Text) + 8
		if n > 0 && size+cost > batchBytesLimit {
			break
		}
		size += cost
		n++
	}
	if boundary := partBoundary(lines, n, boundaries); boundary < n {
		for _, line := range lines[boundary:n] {
			size -= len(line.Text) + 8
		}
		n = boundary
	}
	return n, size
}

// queueWindow submits a numbered window or retains its original rows when no request is possible.
func (lane *reviewLane) queueWindow(ctx context.Context, p part, size, at int, rows []review.Line) {
	batch := &lane.batch
	oversize := size > batchBytesLimit
	if oversize || p.ChangedRows == 0 || batch.bytes+size > batchBytesLimit || len(batch.parts) == batchPartsLimit {
		lane.flush(ctx)
	}
	if oversize || p.ChangedRows == 0 || lane.err != nil || ctx.Err() != nil {
		lane.leaveOpen(p, oversize)
		return
	}
	p.ID = len(batch.parts) + 1
	p.numberRows(rows, at)
	batch.parts = append(batch.parts, p)
	batch.bytes += size
}

// leaveOpen preserves unsent lines and distinguishes oversized sections from interrupted work.
func (lane *reviewLane) leaveOpen(p part, oversize bool) {
	block := review.Block{Lines: p.lines}
	if p.ChangedRows > 0 {
		if oversize {
			block.Open = review.Uncovered
		}
		lane.open.sections++
		lane.open.rows += p.ChangedRows
	}
	p.hunk.Blocks = append(p.hunk.Blocks, block)
}

// numberRows adds line numbers, binding hints and adjacent context to a diff window.
func (p *part) numberRows(rows []review.Line, at int) {
	n := len(p.lines)
	p.Section = p.hunk.Header
	p.RowCount = n
	p.Whole = n == len(rows)
	p.Rows = make([]string, n)
	for i, line := range p.lines {
		p.Rows[i] = fmt.Sprintf("%d %s%s", i+1, line.Kind, line.Text)
	}
	p.Bindings, p.SharedInputs = bindingHints(p.bindings, p.lines)
	p.Before = neighboringRows(rows[max(0, at-3):at])
	p.After = neighboringRows(rows[at+n : min(len(rows), at+n+3)])
}

// partBoundary chooses a window length near the row limit, preferring whole declarations.
func partBoundary(lines []review.Line, limit int, boundaries map[int]bool) int {
	if limit == len(lines) {
		return limit
	}
	for end := limit; end > limit/3; end-- {
		if boundaries[lines[end-1].New] {
			for end < limit && strings.TrimSpace(lines[end].Text) == "" {
				end++
			}
			return end
		}
	}
	for end := limit; end > limit*3/4; end-- {
		if strings.TrimSpace(lines[end-1].Text) == "" {
			return end
		}
	}
	return limit
}

// neighboringRows returns marked context lines or nil if the excerpt would exceed its size
// budget.
func neighboringRows(lines []review.Line) []string {
	var rows []string
	size := 0
	for _, line := range lines {
		size += len(line.Text) + 1
		if size > 800 {
			return nil
		}
		rows = append(rows, string(line.Kind)+line.Text)
	}
	return rows
}
