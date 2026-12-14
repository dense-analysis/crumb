package main

import (
	"encoding/json"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/dense-analysis/crumb/internal/compression"
)

// accept records unambiguous answers against the original operations in this request.
func (r stepRequest) accept(text string, answers map[*stepInput]string) {
	decoded := decodeStepAnswers(text)
	if len(decoded) == 0 && len(r.files) == 1 {
		decoded = decodeWrappedAnswers(text, r.files[0].Path)
	}
	var frequency map[string]int
	if r.kind == nameStep {
		frequency = r.nameCounts(decoded)
	}
	for _, step := range r.ordered {
		answer, ok := decoded[strconv.Itoa(step.ID)]
		if !ok {
			continue
		}
		name := strings.TrimSpace(answer)
		if r.kind == nameStep && (frequency[name] >= 4 || misplacedName(step, r.ordered, name)) {
			continue
		}
		answers[step] = answer
	}
}

// nameCounts detects repeated placeholder names without counting explicit keeps.
func (r stepRequest) nameCounts(decoded map[string]string) map[string]int {
	frequency := make(map[string]int)
	for _, step := range r.ordered {
		if name := strings.TrimSpace(decoded[strconv.Itoa(step.ID)]); helperName.MatchString(name) {
			frequency[name]++
		}
	}
	return frequency
}

// stepResults assembles accepted step answers into complete partitions with visible gaps.
func stepResults(parts []part, answers map[*stepInput]string) *completion {
	result := &completion{}
	for _, p := range parts {
		var blocks []modelBlock
		at := 0
		for j := range p.steps {
			step := &p.steps[j]
			if at < step.first {
				blocks = append(blocks, modelBlock{End: step.first, Keep: true})
			}
			answer, ok := answers[step]
			block := modelBlock{End: step.end}
			if ok {
				block = step.answerBlock(parts, answer)
			}
			blocks = append(blocks, block)
			at = step.end
		}
		if at < len(p.lines) {
			blocks = append(blocks, modelBlock{End: len(p.lines), Keep: true})
		}
		valid, _, _ := salvagePartition(p, blocks, nil)
		result.Parts = append(result.Parts, modelPart{ID: p.ID, Blocks: valid})
	}
	return result
}

// answerBlock translates a model decision into a code preview, prose brief or explicit keep.
func (s stepInput) answerBlock(parts []part, answer string) modelBlock {
	preview := strings.Trim(answer, "\n")
	block := modelBlock{End: s.end, Keep: preview == ""}
	if s.kind != proseStep {
		block.Replacement = s.preview(preview)
		return block
	}
	preview = restoreListMarker(s.Source, preview)
	if !compression.SavesSpace(compression.Size(s.Source), preview) {
		block.Keep = true
	} else if supportedDetails(s.Source, preview) && !belongsElsewhere(parts, s, preview) {
		block.Brief = preview
	}
	return block
}

// preview builds a preview from the answer or returns empty text if it cannot represent the step.
func (s stepInput) preview(answer string) string {
	trimmed := strings.TrimSpace(answer)
	if s.call != nil && helperName.MatchString(trimmed) {
		return s.call.preview(trimmed, s.Outputs)
	}
	if !s.validPreview(trimmed) {
		return ""
	}
	if s.call != nil || s.Assign == "" {
		return answer
	}
	return s.scriptPreview(trimmed)
}

// validPreview rejects copies, ungrounded calls, and bare names without a call site.
func (s stepInput) validPreview(trimmed string) bool {
	if trimmed == "" || strings.Contains(s.Source, trimmed) {
		return false
	}
	if path.Ext(s.file) == ".go" && !groundedGoCall(s.Source, trimmed) {
		return false
	}
	return s.Assign != "" || !helperName.MatchString(trimmed)
}

// scriptPreview builds a single assignment from a helper name or a complete call.
func (s stepInput) scriptPreview(answer string) string {
	if strings.Contains(answer, "\n") {
		return ""
	}
	if helperName.MatchString(answer) {
		if s.target == answer {
			return ""
		}
		answer += "(" + strings.Join(s.inputs, ", ") + ")"
		if path.Ext(s.file) == ".rs" && strings.Contains(s.Source, "?") {
			answer += "?"
		}
	}
	return s.assignment(path.Ext(s.file), answer)
}

// assignment restores the local target and terminator while rejecting unrelated statements.
func (s stepInput) assignment(ext, answer string) string {
	// Some models return a whole assignment even when asked for a call.
	if m := simpleAssignment.FindStringSubmatch(answer); m != nil {
		if m[2] != s.target {
			return ""
		}
		if strings.HasPrefix(s.Assign, "let mut ") && strings.HasPrefix(m[1], "let ") {
			s.Assign = m[1]
		}
		answer = strings.TrimSpace(strings.TrimPrefix(answer, m[1]))
	}
	if !strings.Contains(answer, "(") || strings.Contains(strings.TrimSuffix(answer, ";"), ";") {
		return ""
	}
	switch ext {
	case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".rs":
		answer = strings.TrimSuffix(answer, ";") + ";"
	}
	return s.Assign + " " + answer
}

var nameWord = regexp.MustCompile(`[A-Z][a-z]+|[A-Z]+|[a-z]+|[0-9]+`)

// nameTerms extracts searchable words from a proposed helper name.
func nameTerms(name string) []string {
	var words []string
	for _, word := range nameWord.FindAllString(name, -1) {
		if len(word) >= 3 {
			word = strings.ToLower(word)
			if len(word) > 4 {
				word = strings.TrimSuffix(word, "s")
			}
			words = append(words, word)
		}
	}
	return words
}

// overlap counts preview terms that occur in the source regardless of case.
func overlap(source string, terms []string) int {
	source = strings.ToLower(source)
	n := 0
	for _, term := range terms {
		if strings.Contains(source, term) {
			n++
		}
	}
	return n
}

// misplacedName detects names with stronger evidence in a different operation.
func misplacedName(step *stepInput, siblings []*stepInput, name string) bool {
	if len(siblings) < 2 || !helperName.MatchString(name) {
		return false
	}
	words := nameTerms(name)
	own := overlap(step.Source, words)
	if own == len(words) {
		return false
	}
	for _, other := range siblings {
		if other == step {
			continue
		}
		if n := overlap(other.Source, words); n > own && (own == 0 || n >= own+2 || other.file != step.file) {
			return true
		}
	}
	return false
}

// Some providers wrap a single file's answers in its path. Only unwrap
// one unambiguous key matching the actual request.
func decodeWrappedAnswers(text, path string) map[string]string {
	d := json.NewDecoder(strings.NewReader(unfence(text)))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil
	}
	if tok, err := d.Token(); err != nil || tok != path {
		return nil
	}
	var raw json.RawMessage
	if d.Decode(&raw) != nil || d.More() {
		return nil
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') {
		return nil
	}
	if strings.TrimSpace(unfence(text)[d.InputOffset():]) != "" {
		return nil
	}
	return decodeStepAnswers(string(raw))
}

// Keep complete entries before a truncated reply. Reject both occurrences
// of an ambiguous ID so the last value cannot silently override the first.
func decodeStepAnswers(text string) map[string]string {
	text = unfence(text)
	// A provider can hit its output limit before closing a Markdown fence.
	text = strings.TrimPrefix(strings.TrimPrefix(text, "```json\n"), "```\n")
	answers := map[string]string{}
	seen := map[string]bool{}
	// Some chat servers emit one object per ID, separated by commas.
	// Only consume a following object at an actual JSON boundary.
	for len(text) > 0 {
		d := json.NewDecoder(strings.NewReader(text))
		if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
			break
		}
		if !readStepEntries(d, seen, answers) {
			break
		}
		if tok, err := d.Token(); err != nil || tok != json.Delim('}') {
			break
		}
		tail, more := strings.CutPrefix(strings.TrimSpace(text[d.InputOffset():]), ",")
		if !more {
			break
		}
		text = strings.TrimSpace(tail)
	}
	return answers
}

// readStepEntries retains complete strings before a truncation and drops all duplicate IDs.
func readStepEntries(d *json.Decoder, seen map[string]bool, answers map[string]string) bool {
	for d.More() {
		key, err := d.Token()
		id, ok := key.(string)
		if err != nil || !ok {
			return false
		}
		if seen[id] {
			delete(answers, id)
		}
		var raw json.RawMessage
		if d.Decode(&raw) != nil {
			return false
		}
		if !seen[id] && len(raw) > 0 && raw[0] == '"' {
			var answer string
			if json.Unmarshal(raw, &answer) == nil {
				answers[id] = answer
			}
		}
		seen[id] = true
	}
	return true
}

var concreteDetails = regexp.MustCompile(
	`(?i)\b(?:defaults?|always|never|disabled|enabled)\b` +
		`|(?:^|[^a-z0-9_-])(?:[0-9]+(?:\.[0-9]+)*)\b%?` +
		`|(?:^|[[:space:]]|\x60)-{1,2}[a-z][a-z0-9-]*`,
)

// Keep unsupported claims about quantities, defaults and flags visible in
// the original. This cannot establish that the whole sentence is accurate.
func supportedDetails(source, preview string) bool {
	if preview == "" {
		return true
	}
	seen := map[string]bool{}
	normalize := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		return strings.TrimLeftFunc(s, func(r rune) bool {
			return r != '-' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
		})
	}
	for _, v := range concreteDetails.FindAllString(source, -1) {
		seen[normalize(v)] = true
	}
	for _, v := range concreteDetails.FindAllString(preview, -1) {
		if !seen[normalize(v)] {
			return false
		}
	}
	return true
}

// restoreListMarker restores a missing list prefix while leaving explicit Markdown markers
// intact.
func restoreListMarker(source, preview string) string {
	preview = strings.TrimSpace(preview)
	marker := markdownMarker.FindString(strings.TrimSpace(source))
	if preview != "" && marker != "" && !strings.HasPrefix(marker, "#") && !markdownMarker.MatchString(preview) {
		return marker + preview
	}
	return preview
}

// proseTerms returns the distinct words long enough to help locate a preview's source.
func proseTerms(text string) []string {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsDigit(r) && !unicode.IsLetter(r)
	})
	seen := make(map[string]bool)
	var terms []string
	for _, word := range words {
		if len(word) >= 4 && !seen[word] {
			terms = append(terms, word)
			seen[word] = true
		}
	}
	return terms
}

// belongsElsewhere detects answers that match another paragraph much more closely.
func belongsElsewhere(parts []part, step stepInput, preview string) bool {
	text := strings.TrimPrefix(preview, markdownMarker.FindString(preview))
	if strings.Contains(step.Source, text) {
		return false
	}
	terms := proseTerms(text)
	own := overlap(step.Source, terms)
	for _, p := range parts {
		for _, s := range p.steps {
			if s.ID == step.ID {
				continue
			}
			if strings.Contains(s.Source, text) {
				return true
			}
			if n := overlap(s.Source, terms); n >= 3 && n >= own+2 && 3*n >= 2*len(terms) {
				return true
			}
		}
	}
	return false
}
