package main

import (
	"context"
	"path"
	"regexp"
	"strings"

	"github.com/dense-analysis/crumb/internal/review"
)

// stepKind selects the answer format, prompt and token budget for a planned operation.
type stepKind uint8

const (
	codeStep stepKind = iota
	nameStep
	proseStep
)

var stepModes = [...]struct {
	prompt string // Instructions for this kind of answer.
	tokens int    // Output allowance per operation on compatible chat servers.
}{
	codeStep:  {stepPrompt, 96},
	nameStep:  {namingPrompt, 32},
	proseStep: {prosePrompt, 64},
}

// stepInput describes one locally delimited operation for the model.
type stepInput struct {
	ID       int      `json:"id"`                // One-based step number in the current request.
	Scope    string   `json:"scope,omitempty"`   // Enclosing declaration or heading for context.
	Assign   string   `json:"assign,omitempty"`  // Assignment prefix supplied by the local planner.
	Outputs  []string `json:"outputs,omitempty"` // Bindings that must survive the replacement.
	Source   string   `json:"source"`            // Original text of the operation without diff markers.
	target   string   // Script assignment target that the preview must preserve.
	file     string   // Source path used to detect answers for another step.
	kind     stepKind // Request that owns this operation.
	stepSpan          // Local row range and call plan for rebuilding the fold.
}

// stepFile groups planned operations from a file for a compact request.
type stepFile struct {
	Path    string      `json:"path"`              // File path identifying the source language.
	Earlier []string    `json:"earlier,omitempty"` // Recent previews for context across batches.
	Steps   []stepInput `json:"blocks"`            // Operations to review in source order.
}

const maxBatchSteps = 24

var simpleAssignment = regexp.MustCompile(`^((?:(?:const|let(?: mut)?|var)\s+)?([a-zA-Z_$][a-zA-Z0-9_$]*)\s*(?::=|=))\s*[^=>]`)
var helperName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{3,88}$`)

// bindOutput records the assignment prefix and drops context made redundant by it.
func (s *stepInput) bindOutput() {
	if s.call != nil {
		s.kind = nameStep
		s.Assign = strings.TrimSpace(s.call.bind(s.Outputs))
		s.Scope = ""
		return
	}
	if len(s.Outputs) > 1 || len(s.inputs) == 0 {
		return
	}
	for line := range strings.SplitSeq(s.Source, "\n") {
		m := simpleAssignment.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			break
		}
		if s.acceptsTarget(m[1], m[2]) {
			s.kind = nameStep
			s.Assign = m[1]
			s.target = m[2]
		}
	}
	if s.kind == nameStep {
		s.Scope = ""
		s.Outputs = nil
	}
}

// acceptsTarget recognizes a single known output or an explicit Rust binding.
func (s stepInput) acceptsTarget(prefix, target string) bool {
	known := len(s.Outputs) == 1 && target == s.Outputs[0]
	return known || path.Ext(s.file) == ".rs" && strings.HasPrefix(prefix, "let ")
}

// stepLoad tracks independent batch limits for each answer format.
type stepLoad [len(stepModes)]struct {
	count int // Number of operations in this request.
	bytes int // Estimated request bytes including per-step overhead.
}

// plus returns the combined operation counts and byte estimates for each request type.
func (load stepLoad) plus(other stepLoad) stepLoad {
	for i := range load {
		load[i].count += other[i].count
		load[i].bytes += other[i].bytes
	}
	return load
}

// full reports whether either request would exceed its count or size limit.
func (load stepLoad) full() bool {
	for _, r := range load {
		if r.count > maxBatchSteps || r.bytes > batchBytesLimit {
			return true
		}
	}
	return false
}

// stepInput collects a span's source and the bindings its replacement must preserve.
func (p part) stepInput(span stepSpan) stepInput {
	rows := p.lines[span.first:span.end]
	source := strings.TrimSuffix(review.Source(rows, false), "\n")
	step := stepInput{Scope: span.scope, Source: source, stepSpan: span, file: p.Path}
	if p.Documentation {
		step.kind = proseStep
	} else {
		for _, b := range externalBindings(p.bindings, rows) {
			step.Outputs = append(step.Outputs, b.name)
		}
		step.bindOutput()
	}
	return step
}

// load charges each step only to its own naming or preview request.
func (step stepInput) load() stepLoad {
	var cost stepLoad
	cost[step.kind].count = 1
	cost[step.kind].bytes = len(step.Source) + len(step.Scope) + len(step.Assign) + 64
	return cost
}

// plannedParts splits at statement boundaries and includes gaps so each row is consumed once.
func plannedParts(p part, spans []stepSpan, used stepLoad) []part {
	var result []part
	first, last := 0, 0
	current := p
	for _, span := range spans {
		if span.first < last || span.end <= span.first || span.end > len(p.lines) {
			return nil
		}
		last = span.end
		step := p.stepInput(span)
		cost := step.load()
		if cost.full() {
			continue
		}
		if used.plus(current.load).plus(cost).full() {
			if len(current.steps) > 0 {
				current.lines = p.lines[first:span.first]
				result = append(result, current)
				first = span.first
				current = p
			}
			used = stepLoad{}
		}
		step.first -= first
		step.end -= first
		current.steps = append(current.steps, step)
		current.load = current.load.plus(cost)
	}
	if len(current.steps) > 0 {
		current.lines = p.lines[first:]
		result = append(result, current)
	}
	return result
}

// stepRequest pairs a compact prompt payload with the original operations it describes.
type stepRequest struct {
	files   []stepFile   // File context and serialized operations.
	ordered []*stepInput // Original operations indexed by one-based answer ID.
	rows    int          // Total source rows included in this request.
	kind    stepKind     // Answer format shared by all operations.
}

// newStepRequest assigns local IDs to operations that need the same kind of answer.
func newStepRequest(parts []part, kind stepKind) stepRequest {
	r := stepRequest{kind: kind}
	for _, p := range parts {
		f := stepFile{Path: p.Path, Earlier: p.EarlierPreviews}
		var scope string
		for j := range p.steps {
			step := &p.steps[j]
			if step.kind != kind {
				continue
			}
			r.ordered = append(r.ordered, step)
			step.ID = len(r.ordered)
			r.rows += step.end - step.first
			input := *step
			if kind == nameStep {
				input.Outputs = nil
			}
			if input.Scope == scope {
				input.Scope = ""
			} else {
				scope = input.Scope
			}
			f.Steps = append(f.Steps, input)
		}
		if len(f.Steps) > 0 {
			r.files = append(r.files, f)
		}
	}
	return r
}

// completeSteps requests helper names separately from full previews and preserves partial results on failure.
func (c *modelClient) completeSteps(ctx context.Context, parts []part) (*completion, error) {
	answers := make(map[*stepInput]string)
	sent := false
	for _, kind := range [...]stepKind{nameStep, codeStep, proseStep} {
		r := newStepRequest(parts, kind)
		if len(r.files) == 0 {
			continue
		}
		input, err := promptInput(r.files)
		if err != nil {
			return nil, err
		}
		if sent {
			c.batch++
		}
		sent = true
		c.turn, c.steps, c.rows, c.parts = 1, len(r.ordered), r.rows, len(r.files)
		text, err := c.stepTurn(ctx, r.kind, input)
		if err != nil {
			return stepResults(parts, answers), err
		}
		r.accept(text, answers)
	}
	return stepResults(parts, answers), nil
}

// stepTurn requests one set of step answers and returns the model's text.
func (c *modelClient) stepTurn(ctx context.Context, kind stepKind, input string) (string, error) {
	mode := stepModes[kind]
	if !c.responses {
		req := c.chatRequest(mode.prompt, input, nil)
		// Bound runaway copies on compatible chat servers. The limit
		// would also consume reasoning tokens on some reasoning models.
		if !c.official && c.reasoningEffort == "" {
			req.MaxTokens = min(1536, 128+c.steps*mode.tokens)
		}
		answer, err := c.exchange(ctx, req)
		return answer.Content, err
	}
	r := responseRequest{Instructions: mode.prompt}
	c.startResponses(&r, input)
	_, items, err := c.responsesTurn(ctx, r, "", 0)
	if err != nil {
		return "", err
	}
	_, text, err := responseContent(items)
	return text, err
}
