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
	"github.com/dense-analysis/crumb/internal/review"
)

// pluginSession owns one stdio connection and its in-memory review and viewer.
type pluginSession struct {
	ctx        context.Context // Lifetime of the host connection across tool calls.
	mu         sync.Mutex      // Serializes changes to the pending turn and viewer.
	active     *hostReview     // Review awaiting the next proposal, if any.
	stopViewer func()          // Stops and reaps the previous local viewer.
	tempDir    string          // Private session files when persistent storage is unavailable.
}

// servePlugin runs the local tools without loading standalone provider settings.
func servePlugin(ctx context.Context) error {
	if err := grammarfiles.Configure(); err != nil {
		return err
	}
	return serveMCP(ctx, os.Stdin, os.Stdout)
}

// generateInput describes the Git selection and optional local export.
type generateInput struct {
	Repository string       `json:"repository,omitempty"` // Checkout directory, relative to the host or absolute.
	Source     changeSource `json:"source"`               // Input mode.
	Changes    string       `json:"changes,omitempty"`    // Verbatim plugin request for automatic selection.
	Revision   string       `json:"revision,omitempty"`   // Comparison.
	Output     string       `json:"output,omitempty"`     // Destination.
	NoCache    bool         `json:"no_cache,omitempty"`   // Skip reuse and persistent review storage.
}

// command validates the Git selection and any requested local export.
func (in generateInput) command() (reviewCommand, error) {
	o := reviewCommand{source: in.Source, revision: in.Revision, noCache: in.NoCache}
	if in.Changes != "" {
		return o, errors.New("only request accepts changes")
	}
	switch in.Source {
	case "working", "staged", "unstaged":
		if in.Revision != "" {
			return o, errors.New("only comparison accepts a revision")
		}
	case "comparison":
		if in.Revision == "" {
			return o, errors.New("supply a Git revision or range")
		}
	default:
		return o, errors.New("choose working, staged, unstaged or comparison")
	}
	if in.Output == "" {
		return o, nil
	}
	var err error
	o.destination, err = in.export()
	return o, err
}

// export restricts agents to a local filename and protects unrelated files from replacement.
func (in generateInput) export() (destination, error) {
	if !filepath.IsLocal(in.Output) || filepath.Base(in.Output) != in.Output || !strings.HasSuffix(in.Output, ".crumb.diff") {
		return destination{}, errors.New("choose a .crumb.diff filename in the selected directory")
	}
	path, err := filepath.Abs(filepath.Join(in.Repository, in.Output))
	if err != nil {
		return destination{}, err
	}
	target := destination{output: path}
	_, err = target.readOutput()
	return target, err
}

// hostReview pauses a single worker between tool calls without storing source in a side file.
type hostReview struct {
	plan     *reviewPlan        // Frozen input and validated previews.
	command  reviewCommand      // Snapshot of the selected input and destination.
	id       string             // Unique ID of the one outstanding request.
	guidance string             // Last batch's instructions already in the host context.
	requests chan chatRequest   // Next batch or repair request from the planner.
	replies  chan message       // Host model's proposal for the pending request.
	done     chan error         // Final worker status.
	cancel   context.CancelFunc // Releases a worker on replacement or cancellation.
}

// generate resolves the selection before replacing a pending review or asking the host for help.
func (s *pluginSession) generate(ctx context.Context, input generateInput) (string, error) {
	ctx = context.WithValue(ctx, gitDirectory{}, input.Repository)
	if input.Source == "request" {
		if strings.TrimSpace(input.Changes) == "" || input.Revision != "" {
			return "", errors.New("supply changes without a revision for request")
		}
		action, ok := matchReview(ctx, input.Changes)
		if !ok {
			return interpretReview(input.Changes), nil
		}
		if action.view.Path != "" {
			action.view.Repository = input.Repository
			return action.prompt(), nil
		}
		input.Source, input.Revision = action.generate.Source, action.generate.Revision
		input.NoCache = input.NoCache || action.generate.NoCache
		input.Changes = ""
	}
	o, err := input.command()
	if err != nil {
		return "", err
	}
	plan, err := o.plan(ctx)
	if err != nil {
		return "", err
	}
	if s.active != nil {
		s.active.cancel()
	}
	work, cancel := context.WithCancel(context.WithValue(s.ctx, gitDirectory{}, input.Repository))
	s.active = &hostReview{
		plan: plan, command: o, cancel: cancel,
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
		return s.save(ctx, h)
	case <-ctx.Done():
		h.cancel()
		s.active = nil
		return "", ctx.Err()
	}
}

// save keeps an unnamed review available to the viewer even when the user cache is unwritable.
func (s *pluginSession) save(ctx context.Context, h *hostReview) (string, error) {
	o := h.command
	if o.output == "" {
		o.destination = o.cache
	}
	h.plan.reused.apply()
	data, err := review.EncodeArtifact(h.plan.result, h.plan.patch)
	if err != nil {
		return "", err
	}
	if o.output != "" {
		err := o.publishReview(ctx, data)
		if err == nil {
			return strings.TrimSpace("Saved " + o.output + "\n" + h.plan.result.Notice), nil
		}
		if !o.cached || !storageDenied(err) {
			return "", err
		}
	}
	path, err := s.temporaryFile(".crumb.diff")
	if err != nil {
		return "", err
	}
	if err := (destination{output: path}).writeOutput(ctx, data); err != nil {
		return "", err
	}
	return strings.TrimSpace("Saved " + path + "\nTemporary review until disconnect.\n" + h.plan.result.Notice), nil
}

// temporaryFile reserves a unique name in the private directory removed on disconnect.
func (s *pluginSession) temporaryFile(suffix string) (string, error) {
	if s.tempDir == "" {
		dir, err := os.MkdirTemp("", "crumb-*")
		if err != nil {
			return "", err
		}
		s.tempDir = dir
	}
	return filepath.Join(s.tempDir, rand.Text()+suffix), nil
}
