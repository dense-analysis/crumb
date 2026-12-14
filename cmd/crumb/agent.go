package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/dense-analysis/crumb/internal/compression"
	"github.com/dense-analysis/crumb/internal/review"
)

const agentTurns = 6

var coverageTool = json.RawMessage(`{
  "type": "function",
  "function": {
    "name": "check_coverage",
    "description": "Check coverage and compression. Code previews saving under 25% stay open. Repair only the reported ranges.",
    "parameters": {
      "type": "object",
      "properties": {
        "proposal": {
          "type": "string",
          "description": "The proposed parts/groups JSON object, serialized as a string"
        }
      },
      "required": ["proposal"],
      "additionalProperties": false
    }
  }
}`)

var inspectTool = json.RawMessage(`{
  "type": "function",
  "function": {
    "name": "inspect_diff",
    "description": "Read numbered rows of a batch part. A range may contain at most 60 rows.",
    "parameters": {
      "type": "object",
      "properties": {
        "part": {
          "type": "integer"
        },
        "start": {
          "type": "integer"
        },
        "end": {
          "type": "integer"
        }
      },
      "required": ["part", "start", "end"],
      "additionalProperties": false
    }
  }
}`)

// agentAction is a tool request encoded in the model's message text.
type agentAction struct {
	Tool      string          `json:"tool"`      // Name of the requested operation.
	Arguments json.RawMessage `json:"arguments"` // JSON payload decoded by the selected tool.
}

// coverageAgent retains the best decisions across repair turns for one batch.
type coverageAgent struct {
	previousRejected string                // Last rejected draft and feedback, used to detect retries.
	bestCoverage     int                   // Highest number of changed rows covered during repairs.
	flatDrafts       int                   // Consecutive drafts without a coverage gain.
	stalled          bool                  // Whether repeated proposals should stop the repair loop.
	accepted         bool                  // Whether check_coverage accepted the submitted draft.
	parts            []part                // Batch inputs in one-based part ID order.
	best             map[int]modelPart     // Best valid partition retained for each part ID.
	scores           map[int]coverageScore // Coverage of the retained partitions by part ID.
	groups           []modelGroup          // Accepted previews spanning consecutive hunks.
	grouped          map[int]bool          // Part IDs already handled by a group decision.
	bindingIssues    map[int][]string      // Missing binding information to report by part ID.
	syntaxIssues     map[int][]string      // Invalid replacements to report by part ID.
}

// coverageScore ranks proposed partitions by the changed rows they cover.
type coverageScore struct {
	folded         int // Changed rows hidden by valid previews.
	kept           int // Changed rows explicitly left visible.
	largestOpenRun int // Longest stretch of undecided changed rows.
}

// newCoverageAgent starts a batch with no accepted folds or pending repairs.
func newCoverageAgent(parts []part) *coverageAgent {
	return &coverageAgent{
		parts: parts, best: make(map[int]modelPart), scores: make(map[int]coverageScore),
		grouped: make(map[int]bool), bindingIssues: make(map[int][]string), syntaxIssues: make(map[int][]string),
	}
}

// proposal retains the best valid decisions from a draft and returns any repair instructions.
func (a *coverageAgent) proposal(content string) (feedback string) {
	defer func() {
		if feedback != "" {
			a.noteRejected(content, feedback)
		}
	}()
	draft, err := decodeBriefs(content)
	if err != nil {
		if gaps := a.feedback(); gaps != "" {
			return "Invalid draft. Return parts or groups with inclusive 1-based end rows.\n" + gaps
		}
		return ""
	}
	a.acceptGroups(draft.Groups)
	a.considerParts(draft.Parts)
	return a.feedback()
}

// noteRejected stops repeated drafts and retries that no longer improve coverage.
func (a *coverageAgent) noteRejected(content, feedback string) {
	current := strings.TrimSpace(content) + "\x00" + feedback
	covered := 0
	for id, score := range a.scores {
		if !a.grouped[id] {
			covered += score.folded
		}
	}
	for id := range a.grouped {
		covered += changedRows(a.parts[id-1].lines)
	}
	if covered > a.bestCoverage {
		a.bestCoverage, a.flatDrafts = covered, 0
	} else if a.previousRejected != "" {
		a.flatDrafts++
	}
	a.stalled = current == a.previousRejected || a.flatDrafts >= 2
	a.previousRejected = current
}

// acceptGroups reserves consecutive whole hunks and retains group previews that save space.
func (a *coverageAgent) acceptGroups(groups []modelGroup) {
	for _, group := range groups {
		members := group.members(a.parts, func(id int) bool { return a.grouped[id] })
		if len(members) == 0 {
			continue
		}
		if group.Replacement != "" && !groupSavesSpace(members, group.Replacement) {
			for _, p := range members {
				keep := modelBlock{End: len(p.lines), Keep: true}
				a.consider(p, modelPart{ID: p.ID, Blocks: []modelBlock{keep}})
			}
			continue
		}
		a.groups = append(a.groups, group)
		for _, p := range members {
			a.grouped[p.ID] = true
		}
	}
}

// considerParts ignores duplicates and parts already covered by groups.
func (a *coverageAgent) considerParts(parts []modelPart) {
	seen := make(map[int]int, len(parts))
	for _, proposal := range parts {
		seen[proposal.ID]++
	}
	for _, proposal := range parts {
		id := proposal.ID
		if id < 1 || id > len(a.parts) || seen[id] != 1 || a.grouped[id] {
			continue
		}
		a.consider(a.parts[id-1], proposal)
	}
}

// consider retains the best partition and the issues needed to repair gaps in this part.
func (a *coverageAgent) consider(p part, proposal modelPart) {
	id := p.ID
	var missing, invalid []string
	proposal.Blocks, missing, invalid = salvagePartition(p, proposal.Blocks, a.best[id].Blocks)
	blocks := applyBriefs(p.lines, proposal.Blocks, p.Documentation)
	if blocks == nil {
		return
	}
	score := scorePartition(blocks, proposal.Blocks)
	old, exists := a.scores[id]
	if !exists || score.betterThan(old) {
		a.best[id], a.scores[id] = proposal, score
		a.bindingIssues[id] = missing
		a.syntaxIssues[id] = invalid
		return
	}
	if old.folded < changedRows(p.lines) {
		if len(missing) > 0 {
			a.bindingIssues[id] = missing
		}
		if len(invalid) > 0 {
			a.syntaxIssues[id] = invalid
		}
	}
}

// betterThan prefers more folded changes and breaks ties by the longest remaining gap.
func (score coverageScore) betterThan(old coverageScore) bool {
	if score.folded != old.folded {
		return score.folded > old.folded
	}
	return score.largestOpenRun < old.largestOpenRun
}

// scorePartition counts folded and explicitly kept changes and tracks the largest undecided run.
func scorePartition(blocks []review.Block, decisions []modelBlock) coverageScore {
	var score coverageScore
	openRun := 0
	for i, block := range blocks {
		changed := changedRows(block.Lines)
		if decisions[i].Keep {
			score.kept += changed
			openRun = 0
		} else if block.Folded() {
			score.folded += changed
			openRun = 0
		} else {
			openRun += changed
			score.largestOpenRun = max(score.largestOpenRun, openRun)
		}
	}
	return score
}

// salvagePartition retains valid decisions and returns missing bindings and invalid ranges to repair.
func salvagePartition(p part, draft, previous []modelBlock) ([]modelBlock, []string, []string) {
	var issues partitionIssues
	accepted := acceptedBlocks(previous)
	var result []modelBlock
	start := 0
	for _, block := range draft {
		if block.End <= start || block.End > len(p.lines) {
			break
		}
		rows := p.lines[start:block.End]
		if changedRows(rows) == 0 {
			if len(result) > 0 {
				result[len(result)-1].End = block.End
				start = block.End
			}
			continue
		}
		block = issues.validate(p, start, block)
		block = block.preferAccepted(accepted[start])
		result = append(result, block)
		start = block.End
	}
	if start < len(p.lines) && len(result) > 0 {
		if changedRows(p.lines[start:]) == 0 {
			result[len(result)-1].End = len(p.lines)
		} else {
			result = append(result, modelBlock{End: len(p.lines)})
		}
	}
	return result, issues.missing, issues.invalid
}

// acceptedBlocks indexes prior decisions by the start of their covered range.
func acceptedBlocks(previous []modelBlock) map[int]modelBlock {
	accepted := make(map[int]modelBlock)
	from := 0
	for _, block := range previous {
		if block.Folded() || block.Keep {
			accepted[from] = block
		}
		from = block.End
	}
	return accepted
}

// preferAccepted restores an earlier decision when a retry leaves the same range without a preview.
func (block modelBlock) preferAccepted(prior modelBlock) modelBlock {
	if prior.End == block.End && !block.Folded() {
		return prior
	}
	return block
}

// partitionIssues identifies declarations and source ranges that need another draft.
type partitionIssues struct {
	missing []string // Names that must remain visible outside the preview.
	invalid []string // Ranges that failed syntax or documentation checks.
}

// reject marks the range for repair and leaves its source visible.
func (issues *partitionIssues) reject(start, end int) modelBlock {
	issues.invalid = append(issues.invalid, fmt.Sprintf("%d–%d", start+1, end))
	return modelBlock{End: end}
}

// validate distinguishes intentional open rows from unsuitable or invalid previews.
func (issues *partitionIssues) validate(p part, start int, block modelBlock) modelBlock {
	rows := p.lines[start:block.End]
	if block.Folded() {
		block.Keep = false
	}
	core := review.FoldCore(rows, true, true)
	if p.Documentation {
		if compression.SourceSize("", core) == 0 {
			return modelBlock{End: block.End, Keep: true}
		}
		if block.Replacement != "" || !fitsProse(p.Path, core, block.Brief) {
			return issues.reject(start, block.End)
		}
	}
	if !block.validatePreview(rows, p.Documentation) {
		return modelBlock{End: block.End}
	}
	return issues.checkCode(p, core, start, block)
}

// checkCode preserves bindings and surrounding syntax and keeps near-copies open without retrying.
func (issues *partitionIssues) checkCode(p part, core []review.Line, start int, block modelBlock) modelBlock {
	if block.Replacement != "" && !compression.SavesSpace(compression.SourceSize(p.Path, core), block.Replacement) {
		return modelBlock{End: block.End, Keep: true}
	}
	dropped := missingBindings(p.Path, p.bindings, core, block.Replacement)
	if len(dropped) > 0 {
		for _, name := range dropped {
			if !slices.Contains(issues.missing, name) {
				issues.missing = append(issues.missing, name)
			}
		}
		return modelBlock{End: block.End}
	}
	if p.syntax != nil && block.Replacement != "" {
		code, valid := p.syntax.check(core, block.Replacement, review.DeletionFold(core))
		if !valid {
			return issues.reject(start, block.End)
		}
		block.Replacement = code
	}
	return block
}

var markdownMarker = regexp.MustCompile(`^(#{1,6}|[-*+]|[0-9]+[.)]|>)(?:\s+|$)`)

// fitsProse checks whether a prose preview preserves the relevant Markdown structure.
func fitsProse(path string, rows []review.Line, brief string) bool {
	if brief == "" {
		return true
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".mdx", ".markdown":
	default:
		return true
	}
	return fitsMarkdown(rows, brief)
}

// fitsMarkdown preserves the heading or list marker and keeps fences and separate items visible.
func fitsMarkdown(rows []review.Line, brief string) bool {
	marker := func(text string) string {
		return strings.TrimSpace(markdownMarker.FindString(strings.TrimSpace(text)))
	}
	old := review.DeletionFold(rows)
	preview := marker(brief)
	first := true
	for _, row := range rows {
		text := strings.TrimSpace(row.Text)
		if !row.OnSide(old) || text == "" {
			continue
		}
		if !fitsMarkdownLine(text, marker(text), preview, first) {
			return false
		}
		first = false
	}
	return !first
}

// fitsMarkdownLine checks the structural markers allowed at this position in a prose fold.
func fitsMarkdownLine(text, source, preview string, first bool) bool {
	if openingFence(text) != "" {
		return false
	}
	if first {
		return source == preview
	}
	return source == "" && !strings.HasPrefix(preview, "#")
}

// canFold reports whether the part has a changed side eligible for folding.
func (p part) canFold() bool {
	if p.syntax == nil {
		return true
	}
	for _, row := range p.lines {
		if row.Changed() && p.syntax.side(row.Kind == review.Removed).valid {
			return true
		}
	}
	return false
}

// groupSavesSpace checks the saving against the combined source represented by a group.
func groupSavesSpace(members []part, replacement string) bool {
	size := 0
	for _, p := range members {
		size += compression.SourceSize(p.Path, p.lines)
	}
	return compression.SavesSpace(size, replacement)
}

// changedRows counts added and removed rows, excluding unchanged context.
func changedRows(lines []review.Line) int {
	count := 0
	for _, line := range lines {
		if line.Changed() {
			count++
		}
	}
	return count
}

// feedback describes outstanding coverage problems or returns an empty string when done.
func (a *coverageAgent) feedback() string {
	var messages []string
	for _, p := range a.parts {
		total := changedRows(p.lines) - a.scores[p.ID].kept
		if a.grouped[p.ID] || total == 0 || !p.canFold() {
			continue
		}
		draft, ok := a.best[p.ID]
		if !ok {
			messages = append(messages, fmt.Sprintf("part %d: missing or invalid partition; cover rows 1–%d", p.ID, len(p.lines)))
			continue
		}
		folded := a.scores[p.ID].folded
		if folded == total {
			continue
		}
		messages = append(messages, a.repairIssues(p)...)
		if gaps := openRanges(p, draft, folded, total); len(gaps) > 0 {
			messages = append(messages, fmt.Sprintf("part %d: %d/%d changed rows folded; compress open rows %s",
				p.ID, folded, total, strings.Join(gaps, ", ")))
		}
	}
	return strings.Join(messages, "\n")
}

// repairIssues explains the specific binding and syntax changes required for a part.
func (a *coverageAgent) repairIssues(p part) []string {
	var messages []string
	if missing := a.bindingIssues[p.ID]; len(missing) > 0 {
		const message = "part %d: the draft hid declarations used outside their folds: %s. " +
			"Preserve each named binding in the replacement, or leave its declaration visible."
		messages = append(messages, fmt.Sprintf(message, p.ID, strings.Join(missing, ", ")))
	}
	if invalid := a.syntaxIssues[p.ID]; len(invalid) > 0 {
		message := "part %d: replacement did not parse in the surrounding source at rows %s. " +
			"Keep the syntax required at both boundaries, or choose a complete statement or declaration."
		if p.Documentation {
			message = "part %d: use brief at rows %s. Keep Markdown heading and list markers, " +
				"separate headings from paragraphs and leave code fences visible."
		}
		messages = append(messages, fmt.Sprintf(message, p.ID, strings.Join(invalid, ", ")))
	}
	return messages
}

// openRanges returns the gaps worth repairing given the size of the part and current coverage.
func openRanges(p part, draft modelPart, folded, total int) []string {
	size := 0
	for _, line := range p.lines {
		if line.Changed() {
			size += len(line.Text)
		}
	}
	if total < 6 && size < 320 {
		return nil
	}
	minimum := 5
	if folded*100 < total*85 {
		minimum = 1
	}
	blocks := applyBriefs(p.lines, draft.Blocks, p.Documentation)
	return uncoveredRuns(blocks, draft.Blocks, minimum)
}

// uncoveredRuns returns inclusive row ranges for consecutive undecided blocks above the threshold.
func uncoveredRuns(blocks []review.Block, draft []modelBlock, minimum int) []string {
	var gaps []string
	start, gapStart, open := 1, 0, 0
	for i, block := range blocks {
		end := start + len(block.Lines) - 1
		covered := block.Folded() || draft[i].Keep
		if !covered {
			if gapStart == 0 {
				gapStart = start
			}
			open += changedRows(block.Lines)
		}
		if gapStart > 0 && (covered || i == len(blocks)-1) {
			if covered {
				end = start - 1
			}
			if open >= minimum {
				gaps = append(gaps, fmt.Sprintf("%d–%d", gapStart, end))
			}
			gapStart, open = 0, 0
		}
		start += len(block.Lines)
	}
	return gaps
}

// result combines retained groups and individual partitions into a single completion.
func (a *coverageAgent) result() *completion {
	result := &completion{Groups: a.groups}
	for _, p := range a.parts {
		if draft, ok := a.best[p.ID]; ok && !a.grouped[p.ID] {
			result.Parts = append(result.Parts, draft)
		}
	}
	return result
}

// call runs a requested review tool and returns its observation to the model.
func (a *coverageAgent) call(ctx context.Context, ref string, call toolCall) string {
	switch call.Function.Name {
	case "check_coverage":
		// Decode the draft submitted for a coverage check.
		var args struct {
			Proposal string // Serialized JSON containing proposed parts or groups.
		}
		if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil || args.Proposal == "" {
			return "Supply the proposed parts/groups JSON in proposal."
		}
		if feedback := a.proposal(args.Proposal); feedback != "" {
			return feedback
		}
		a.accepted = true
		return "Coverage check passed."
	case "inspect_diff":
		return a.inspect(call)
	case "read_context":
		if ref != "" {
			return readContext(ctx, ref, a.parts, call)
		}
	}
	return "Tool unavailable for this review."
}

// members validates the group preview and returns the consecutive parts it covers.
func (group *modelGroup) members(batch []part, alreadyGrouped func(id int) bool) []part {
	if group.First < 1 || group.Last <= group.First || group.Last > len(batch) {
		return nil
	}
	members := batch[group.First-1 : group.Last]
	for i, p := range members {
		if alreadyGrouped(p.ID) || !p.Whole || p.fileIndex != members[0].fileIndex ||
			p.hunkIndex != members[0].hunkIndex+i {
			return nil
		}
	}
	if !group.validPreview(members) {
		return nil
	}
	return members
}

// validPreview normalizes the shared preview and checks the group's source and bindings.
func (group *modelGroup) validPreview(members []part) bool {
	first := members[0]
	if !group.validatePreview(first.lines, first.Documentation) || !group.Folded() {
		return false
	}
	if len(first.bindings) != 0 || first.Documentation {
		var lines []review.Line
		for i, p := range members {
			lines = append(lines, review.FoldCore(p.lines, i == 0, i == len(members)-1)...)
		}
		if !fitsProse(first.Path, lines, group.Brief) ||
			len(missingBindings(first.Path, first.bindings, lines, group.Replacement)) != 0 {
			return false
		}
	}
	_, valid := validateGroupSyntax(members, group.Replacement, false)
	return valid
}

// validateGroupSyntax checks a grouped replacement in context and optionally retains the accepted
// edits.
func validateGroupSyntax(members []part, replacement string, retain bool) (string, bool) {
	if replacement == "" || members[0].syntax == nil {
		return replacement, true
	}
	folds := make([]syntaxFold, 0, len(members))
	for i, p := range members {
		if p.syntax == nil {
			return "", false
		}
		var code string
		if i == 0 {
			code = replacement
		}
		folds = append(folds, syntaxFold{p.syntax, review.FoldCore(p.lines, i == 0, i == len(members)-1), code})
	}
	return validateSyntaxFolds(folds, retain)
}

// finish returns usable partial work unless cancellation or a fatal error takes precedence.
func (a *coverageAgent) finish(ctx context.Context, err error) (*completion, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if _, ok := errors.AsType[*credentialError](err); ok || errors.Is(err, errWebSocketRequired) {
		return nil, err
	}
	result := a.result()
	if len(result.Parts)+len(result.Groups) == 0 && err != nil {
		return nil, err
	}
	return result, nil
}

// inspect returns a bounded excerpt from a part in the current batch.
func (a *coverageAgent) inspect(call toolCall) string {
	// Read a bounded range from the current batch.
	var args struct {
		Part  int // One-based part ID.
		Start int // First numbered diff row to return.
		End   int // Last numbered diff row to return, inclusive.
	}
	err := json.Unmarshal([]byte(call.Function.Arguments), &args)
	if err != nil || args.Part < 1 || args.Part > len(a.parts) || args.Start < 1 ||
		args.End < args.Start || args.End-args.Start >= 60 || args.End > len(a.parts[args.Part-1].Rows) {
		return "Choose an existing part and a range of up to 60 diff rows."
	}
	var rows strings.Builder
	for i := args.Start; i <= args.End; i++ {
		line := a.parts[args.Part-1].Rows[i-1]
		if rows.Len()+len(line) > 6000 {
			rows.WriteString("[range truncated; request a smaller range]")
			break
		}
		rows.WriteString(line)
		rows.WriteByte('\n')
	}
	return rows.String()
}
