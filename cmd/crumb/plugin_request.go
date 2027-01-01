package main

import (
	"context"
	"regexp"
	"strings"
)

// reviewAction describes the first tool call and how the host should show the result.
type reviewAction struct {
	generate generateInput // Git selection and cache policy for a new review.
	view     viewInput     // Saved review to view instead of generating.
	web      bool          // Show a link without opening the built-in browser.
	terminal bool          // OpenCode will display the saved review itself.
}

var reviewPrefix = regexp.MustCompile(`(?i)^(?:(?:can|could|would) you )?(?:please )?(?:` +
	`(?:generate|create|make|show me|run) (?:a |the )?crumb (?:review|diff) (?:of|for) |` +
	`(?:crumb )?review (?:of |for )?|show me (?:the diff for )?)`)
var reviewSuffix = regexp.MustCompile(`(?i) (?:with|using) crumb$`)
var savedReview = regexp.MustCompile(`^(?i:(?:open|view|show) )?([A-Za-z0-9_./][a-zA-Z0-9_./-]*\.crumb\.diff)$`)

// matchReview accepts only complete, single-line requests and never generates or opens a file.
func matchReview(ctx context.Context, changes string) (reviewAction, bool) {
	var action reviewAction
	text, ok := action.selection(changes)
	if !ok {
		return reviewAction{}, false
	}
	if text == "" {
		action.generate.Source = "working"
		return action, true
	}
	if prefix := reviewPrefix.FindString(text); prefix != "" {
		text = strings.TrimSuffix(strings.TrimPrefix(text, prefix), "?")
		text = strings.TrimSuffix(text, ".")
	}
	text = unquoteSelection(reviewSuffix.ReplaceAllString(text, ""))
	if path := savedReview.FindStringSubmatch(text); path != nil {
		action.view.Path = path[1]
		return action, !action.generate.NoCache && !action.terminal
	}
	if source := localSelection(text); source != "" {
		action.generate.Source = source
		return action, true
	}
	revision, ok := comparison(ctx, text)
	if !ok {
		return reviewAction{}, false
	}
	action.generate.Source, action.generate.Revision = "comparison", revision
	return action, true
}

// unquoteSelection accepts one Markdown code span around a selection or a single ref.
func unquoteSelection(text string) string {
	if len(text) > 2 && text[0] == '`' && text[len(text)-1] == '`' && strings.Count(text, "`") == 2 {
		return text[1 : len(text)-1]
	}
	return text
}

// selection strips an optional command name and records trailing plugin flags.
func (a *reviewAction) selection(changes string) (string, bool) {
	if len(changes) > 1024 || strings.ContainsAny(changes, "\r\n\x00") {
		return "", false
	}
	words := strings.Fields(changes)
	if len(words) > 0 {
		switch words[0] {
		case "$crumb:crumb-review", "$crumb-review", "/crumb:crumb-review", "/crumb-review":
			words = words[1:]
		}
	}
	for len(words) > 0 && strings.HasPrefix(words[len(words)-1], "--") {
		if !a.option(words[len(words)-1]) {
			return "", false
		}
		words = words[:len(words)-1]
	}
	return strings.Join(words, " "), true
}

// option rejects duplicate or conflicting flags instead of guessing their precedence.
func (a *reviewAction) option(flag string) bool {
	switch {
	case flag == "--web" && !a.web && !a.terminal:
		a.web = true
	case flag == "--terminal-host" && !a.web && !a.terminal:
		a.terminal = true
	case flag == "--no-cache" && !a.generate.NoCache:
		a.generate.NoCache = true
	default:
		return false
	}
	return true
}

// localSelection recognizes tracked working tree and index selections without touching Git.
func localSelection(text string) changeSource {
	text = strings.ToLower(text)
	switch text {
	case "all changes", "all my changes", "all the changes":
		return "working"
	}
	text = strings.TrimPrefix(text, "all ")
	if rest, ok := strings.CutPrefix(text, "my "); ok {
		text = rest
	} else {
		text = strings.TrimPrefix(text, "the ")
	}
	switch text {
	case "staged", "staged changes", "staged files", "staged diff", "index", "what's staged", "what i staged":
		return "staged"
	case "unstaged", "unstaged changes", "unstaged files", "unstaged diff", "what's unstaged":
		return "unstaged"
	case "working", "working tree", "working tree changes", "working tree diff", "working directory",
		"local changes", "uncommitted changes", "tracked changes", "staged and unstaged changes":
		return "working"
	}
	return ""
}

var branchRequest = regexp.MustCompile(`(?i)^(?:the )?branch (\S+)$`)
var commitRequest = regexp.MustCompile(`(?i)^(?:(?:the )?changes in )?(?:the )?commit (\S+)$`)
var toRequest = regexp.MustCompile(`(?i)^(?:(?:the )?(?:changes|diff) )?(?:from )?(\S+) (?:up )?(?:to|through|until) (.+)$`)
var betweenRequest = regexp.MustCompile(`(?i)^(?:(?:the )?(?:changes|diff) )?between (\S+) and (.+)$`)
var againstRequest = regexp.MustCompile(`(?i)^(?:this branch|(?:the )?current branch|my branch|HEAD) (?:against|vs\.?) (\S+)$`)
var rangePrefix = regexp.MustCompile(`(?i)^(?:the )?(?:commit range|range|commits) `)
var simpleRevision = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_./-]*([~^][0-9]*)*$`)

// comparison preserves literal Git comparisons and translates explicit requests for commit changes.
func comparison(ctx context.Context, text string) (string, bool) {
	switch strings.ToLower(text) {
	case "last commit", "the last commit", "latest commit", "the latest commit", "most recent commit":
		return checkedRange(ctx, "HEAD^", "..", "HEAD")
	}
	if m := commitRequest.FindStringSubmatch(text); m != nil {
		commit := unquoteSelection(m[1])
		return checkedRange(ctx, commit+"^", "..", commit)
	}
	if m := branchRequest.FindStringSubmatch(text); m != nil {
		branch := unquoteSelection(m[1])
		return branch, knownBranch(ctx, branch)
	}
	if m := againstRequest.FindStringSubmatch(text); m != nil {
		return checkedRange(ctx, unquoteSelection(m[1]), "...", "HEAD")
	}
	for _, pattern := range []*regexp.Regexp{toRequest, betweenRequest} {
		if m := pattern.FindStringSubmatch(text); m != nil {
			return checkedRange(ctx, unquoteSelection(m[1]), "..", rangeDestination(m[2]))
		}
	}
	span := unquoteSelection(rangePrefix.ReplaceAllString(text, ""))
	if left, right, ok := strings.Cut(span, ".."); ok {
		if after, triple := strings.CutPrefix(right, "."); triple {
			return checkedRange(ctx, left, "...", after)
		}
		return checkedRange(ctx, left, "..", right)
	}
	return text, knownRevision(ctx, text)
}

// rangeDestination interprets unquoted phrases for HEAD only at the end of a spoken range.
func rangeDestination(text string) string {
	switch strings.ToLower(text) {
	case "now", "head", "current head", "the current head", "current commit", "the current commit",
		"latest commit", "the latest commit", "last commit", "the last commit", "most recent commit", "the most recent commit":
		return "HEAD"
	}
	return unquoteSelection(text)
}

// knownBranch keeps an explicit branch request from silently selecting a tag or commit ID.
func knownBranch(ctx context.Context, name string) bool {
	if !knownRevision(ctx, name) {
		return false
	}
	out, err := gitOutput(ctx, "rev-parse", "--symbolic-full-name", "--verify", "--end-of-options", name)
	ref := string(out)
	return err == nil && (strings.HasPrefix(ref, "refs/heads/") || strings.HasPrefix(ref, "refs/remotes/"))
}

// checkedRange requires both endpoints to be locally available and unambiguous.
func checkedRange(ctx context.Context, left, dots, right string) (string, bool) {
	return left + dots + right, knownRevision(ctx, left) && knownRevision(ctx, right)
}

// knownRevision excludes options, paths into trees and conflicting names that Git warns about.
func knownRevision(ctx context.Context, ref string) bool {
	if !simpleRevision.MatchString(ref) || strings.Contains(ref, "..") {
		return false
	}
	cmd := gitCommand(ctx, "-c", "core.warnAmbiguousRefs=true", "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	cmd.Env = append(cmd.Env, "GIT_NO_LAZY_FETCH=1")
	var diagnostics strings.Builder
	cmd.Stderr = &diagnostics
	return cmd.Run() == nil && diagnostics.Len() == 0
}
