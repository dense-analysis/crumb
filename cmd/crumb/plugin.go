package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dense-analysis/crumb/internal/grammarfiles"
)

// pluginSession owns one stdio connection and its in-memory review and viewer.
type pluginSession struct {
	ctx        context.Context // Lifetime of the host connection across tool calls.
	mu         sync.Mutex      // Serializes changes to the pending turn and viewer.
	active     *hostReview     // Review awaiting the next proposal, if any.
	stopViewer func()          // Stops and reaps the previous local viewer.
}

// servePlugin runs the local tools without loading standalone provider settings.
func servePlugin(ctx context.Context) error {
	if err := grammarfiles.Configure(); err != nil {
		return err
	}
	return serveMCP(ctx, os.Stdin, os.Stdout)
}

// changeSource selects one of the supported Git comparisons.
type changeSource string

// generateInput describes the Git selection and review file in the host directory.
type generateInput struct {
	Source   changeSource `json:"source"`             // Input mode.
	Revision string       `json:"revision,omitempty"` // Comparison.
	Output   string       `json:"output,omitempty"`   // Destination.
}

// command limits the host to Git inputs and a review file in the current directory.
func (in generateInput) command() (reviewCommand, error) {
	o := reviewCommand{output: in.Output}
	if o.output == "" {
		o.output = "review.crumb.diff"
	}
	if !filepath.IsLocal(o.output) || filepath.Base(o.output) != o.output || !strings.HasSuffix(o.output, ".crumb.diff") {
		return o, errors.New("choose a .crumb.diff filename in the current directory")
	}
	switch in.Source {
	case "working", "staged":
		if in.Revision != "" {
			return o, errors.New("only comparison accepts a revision")
		}
		o.staged = in.Source == "staged"
	case "comparison":
		if in.Revision == "" {
			return o, errors.New("supply a Git revision or range")
		}
		o.revision = in.Revision
	default:
		return o, errors.New("choose working, staged or comparison")
	}
	return o, nil
}

// hostReview pauses a single worker between tool calls without storing source in a side file.
type hostReview struct {
	plan     *reviewPlan        // Frozen input and validated previews.
	output   string             // Absolute destination for the completed artifact.
	id       string             // Unique ID of the one outstanding request.
	guidance string             // Last batch's instructions already in the host context.
	requests chan chatRequest   // Next batch or repair request from the planner.
	replies  chan message       // Host model's proposal for the pending request.
	done     chan error         // Final worker status.
	cancel   context.CancelFunc // Releases a worker on replacement or cancellation.
}

// generate captures one Git patch and returns its first request or the completed review.
func (s *pluginSession) generate(ctx context.Context, input generateInput) (string, error) {
	o, err := input.command()
	if err != nil {
		return "", err
	}
	output, err := filepath.Abs(o.output)
	if err != nil {
		return "", err
	}
	previous, err := o.previousReview()
	if err != nil {
		return "", err
	}
	plan, err := o.prepare(ctx, previous)
	if err != nil {
		return "", err
	}
	if s.active != nil {
		s.active.cancel()
	}
	work, cancel := context.WithCancel(s.ctx)
	s.active = &hostReview{
		plan: plan, output: output, cancel: cancel,
		requests: make(chan chatRequest), replies: make(chan message), done: make(chan error, 1),
	}
	go s.active.run(work)
	return s.next(ctx)
}

// run processes pending batches in order using only the host for model decisions.
func (h *hostReview) run(ctx context.Context) {
	p := h.plan
	client := &modelClient{host: h.exchange, localSyntax: true, reused: p.reused, jobs: 1}
	if len(p.pending) > 0 {
		// The host's model ID is unknown, even if an earlier review recorded one.
		p.result.Model = ""
	}
	var err error
	p.result.Status, p.result.Notice, err = summarizeFiles(ctx, client, p.pending)
	h.done <- err
}

// exchange yields a batch to the host and waits for its reply or cancellation.
func (h *hostReview) exchange(ctx context.Context, request chatRequest) (message, error) {
	select {
	case h.requests <- request:
	case <-ctx.Done():
		return message{}, ctx.Err()
	}
	select {
	case answer := <-h.replies:
		return answer, nil
	case <-ctx.Done():
		return message{}, ctx.Err()
	}
}

// answerInput binds a proposed JSON partition or step map to exactly one request.
type answerInput struct {
	ID       string         `json:"id"`       // Rejects stale answers.
	Proposal map[string]any `json:"proposal"` // Validated by the planner.
}

// answer resumes the worker only when the proposal belongs to the pending request.
func (s *pluginSession) answer(ctx context.Context, input answerInput) (string, error) {
	if input.Proposal == nil {
		return "", errors.New("supply a proposal object")
	}
	if s.active == nil || input.ID != s.active.id {
		return "", errors.New("no matching pending request")
	}
	body, err := json.Marshal(input.Proposal)
	if err != nil {
		return "", err
	}
	select {
	case s.active.replies <- message{Role: "assistant", Content: string(body)}:
		return s.next(ctx)
	case <-ctx.Done():
		return "", ctx.Err()
	case <-s.ctx.Done():
		return "", s.ctx.Err()
	}
}

// next publishes only completed reviews and keeps requests out of the saved patch.
func (s *pluginSession) next(ctx context.Context) (string, error) {
	h := s.active
	select {
	case request := <-h.requests:
		h.id = rand.Text()[:10]
		return h.prompt(request), nil
	case err := <-h.done:
		h.cancel()
		s.active = nil
		if err != nil {
			return "", err
		}
		if err := h.plan.write(ctx, reviewCommand{output: h.output}); err != nil {
			return "", err
		}
		return strings.TrimSpace("Saved " + h.output + "\n" + h.plan.result.Notice), nil
	case <-ctx.Done():
		h.cancel()
		s.active = nil
		return "", ctx.Err()
	}
}
