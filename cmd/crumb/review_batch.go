package main

import (
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/dense-analysis/crumb/internal/review"
)

// reviewLane collects batches in source order for a single worker.
type reviewLane struct {
	client *modelClient        // Worker responsible for model calls and usage.
	batch  reviewBatch         // Pending parts with the same request format.
	recent map[string][]string // Last three short previews for each file.
	open   gaps                // Changed rows that did not receive a usable preview.
	err    error               // Model failure that prevents further requests on this worker.
}

// reviewBatch holds either planned steps or numbered diff windows.
type reviewBatch struct {
	parts []part   // Parts in request order, with one-based IDs.
	bytes int      // Estimated bytes for numbered diff windows.
	load  stepLoad // Accumulated budget for planned steps.
}

// summarizeLane fills a worker's review blocks and returns visible gaps and any generation error.
func summarizeLane(ctx context.Context, client *modelClient, files []review.File) (gaps, error) {
	lane := reviewLane{client: client, recent: make(map[string][]string)}
	for i, file := range files {
		lane.reviewFile(ctx, i, file)
	}
	lane.flush(ctx)
	return lane.open, lane.err
}

// remember retains a small amount of same-file context for subsequent requests.
func (lane *reviewLane) remember(path, replacement string) {
	// The host has already seen its own proposals in the same conversation.
	if lane.client.host != nil || replacement == "" || len(replacement) > 320 {
		return
	}
	history := lane.recent[path]
	history = append(history, replacement)
	lane.recent[path] = history[max(0, len(history)-3):]
}

// prepare removes duplicated context and includes earlier previews only once per file.
func (batch reviewBatch) prepare(recent map[string][]string) {
	seenPaths := make(map[string]bool)
	for i := range batch.parts {
		if i > 0 && batch.parts[i].hunk == batch.parts[i-1].hunk {
			batch.parts[i-1].After = nil
			batch.parts[i].Before = nil
		}
		path := batch.parts[i].Path
		if !seenPaths[path] {
			batch.parts[i].EarlierPreviews = recent[path]
			seenPaths[path] = true
		}
	}
}

// flush submits pending work and applies any usable previews even if generation stopped early.
func (lane *reviewLane) flush(ctx context.Context) {
	batch := lane.batch
	if len(batch.parts) == 0 {
		return
	}
	lane.batch = reviewBatch{}
	batch.prepare(lane.recent)
	result, err := lane.client.complete(ctx, batch.parts)
	if err != nil {
		lane.client.usage.Failed = true
		lane.err = err
	}
	var covered []bool
	var decisions map[int][]modelBlock
	if result != nil {
		covered = applyGroups(batch.parts, result.Groups)
		decisions = result.decisions()
	}
	for _, p := range batch.parts {
		if covered != nil && covered[p.ID-1] {
			if p.hunk.Group != nil {
				lane.remember(p.Path, p.hunk.Group.Replacement)
			}
			p.hunk.Blocks = append(p.hunk.Blocks, review.Block{Lines: p.lines})
			continue
		}
		lane.applyPart(p, decisions[p.ID])
	}
}

// decisions indexes the proposed partitions by part ID and rejects ambiguous duplicates.
func (result completion) decisions() map[int][]modelBlock {
	byID := make(map[int][]modelBlock)
	for _, p := range result.Parts {
		if _, duplicate := byID[p.ID]; duplicate {
			byID[p.ID] = nil
		} else {
			byID[p.ID] = p.Blocks
		}
	}
	return byID
}

// applyPart restores original lines, validates each preview and counts coverage gaps.
func (lane *reviewLane) applyPart(p part, suggestions []modelBlock) {
	blocks := applyBriefs(p.lines, suggestions, p.Documentation)
	if blocks == nil {
		blocks = []review.Block{{Lines: p.lines}}
	}
	for i := range blocks {
		block := &blocks[i]
		p.validateReplacement(block)
		lane.remember(p.Path, block.Replacement)
		if block.Folded() {
			continue
		}
		if i < len(suggestions) && suggestions[i].Keep {
			block.Open = review.Kept
		} else if rows := changedRows(block.Lines); rows != 0 && lane.err == nil {
			block.Open = review.Uncovered
			lane.open.sections++
			lane.open.rows += rows
		}
	}
	p.hunk.Blocks = append(p.hunk.Blocks, blocks...)
}

// validateReplacement normalizes safe code previews and discards ones that break surrounding syntax.
func (p part) validateReplacement(block *review.Block) {
	if p.syntax == nil || block.Replacement == "" {
		return
	}
	core := review.FoldCore(block.Lines, true, true)
	fold := syntaxFold{p.syntax, core, block.Replacement}
	replacement, valid := validateSyntaxFolds([]syntaxFold{fold}, true)
	if !valid {
		block.Replacement = ""
		return
	}
	block.Replacement = replacement
}

// applyGroups attaches valid group previews to the hunks and marks the parts they cover.
func applyGroups(batch []part, groups []modelGroup) []bool {
	covered := make([]bool, len(batch))
	for _, group := range groups {
		members := group.members(batch, func(id int) bool { return covered[id-1] })
		if len(members) == 0 || group.Replacement != "" && !groupSavesSpace(members, group.Replacement) {
			continue
		}
		replacement, valid := validateGroupSyntax(members, group.Replacement, true)
		if !valid {
			continue
		}
		members[0].hunk.Group = &review.Group{
			Count: len(members), Brief: group.Brief, Replacement: replacement, Focus: group.Focus,
		}
		for _, p := range members {
			covered[p.ID-1] = true
		}
	}
	return covered
}

// applyBriefs builds a complete row partition or returns nil for invalid suggestions.
func applyBriefs(lines []review.Line, suggestions []modelBlock, docs bool) []review.Block {
	var blocks []review.Block
	start := 0
	for _, suggestion := range suggestions {
		end := suggestion.End
		if end <= start || end > len(lines) || !suggestion.validatePreview(lines[start:end], docs) {
			return nil
		}
		blocks = append(blocks, review.Block{Preview: suggestion.Preview, Lines: lines[start:end]})
		start = end
	}
	if start != len(lines) {
		return nil
	}
	return blocks
}

// validatePreview normalizes model text and checks that it can represent these changed rows.
func (b *modelBlock) validatePreview(rows []review.Line, docs bool) bool {
	if !slices.ContainsFunc(rows, review.Line.Changed) {
		return false
	}
	if b.Focus != review.Security && b.Focus != review.Performance {
		b.Focus = ""
	}
	b.Brief = strings.TrimSpace(b.Brief)
	b.Replacement = strings.Trim(b.Replacement, "\n")
	if b.Brief != "" {
		return docs && b.Replacement == "" && utf8.RuneCountInString(b.Brief) <= 150 && !strings.ContainsFunc(b.Brief, unicode.IsControl)
	}
	return b.Replacement == "" || (!docs && validCodePreview(b.Replacement))
}

// validCodePreview rejects blank, fenced, oversized or nonprintable replacements.
func validCodePreview(code string) bool {
	if strings.TrimSpace(code) == "" || strings.Contains(code, "```") {
		return false
	}
	if len(code) > 2000 || strings.Count(code, "\n") >= 16 {
		return false
	}
	return !strings.ContainsFunc(code, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\t'
	})
}
