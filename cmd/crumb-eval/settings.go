package main

import (
	"cmp"
	"flag"
	"fmt"
	"strconv"
	"strings"

	"github.com/dense-analysis/crumb/internal/provider"
)

// generatorBaseURL resolves the endpoint shared by the generator and the default judge.
func generatorBaseURL(settings provider.EvaluationSettings) string {
	return cmp.Or(strings.TrimSpace(settings.BaseURL), provider.DefaultBaseURL)
}

// judgeBaseURL returns the configured judge endpoint or the generator default.
func judgeBaseURL(settings provider.EvaluationSettings) string {
	return cmp.Or(strings.TrimSpace(settings.JudgeBaseURL), generatorBaseURL(settings))
}

// applyDefaults fills only omitted grading flags and leaves live trial settings out of candidate comparisons.
func (o *evaluation) applyDefaults(flags *flag.FlagSet) error {
	explicit := make(map[string]bool)
	flags.Visit(func(f *flag.Flag) { explicit[f.Name] = true })
	if !explicit["judge"] {
		o.judge = o.settings.JudgeModel
	}
	o.judge = strings.TrimSpace(o.judge)
	if o.judge == "" {
		return fmt.Errorf("supply -judge or CRUMB_JUDGE_MODEL for semantic grading")
	}
	if !explicit["judge-url"] {
		o.judgeURL = judgeBaseURL(o.settings)
	}
	if strings.TrimSpace(o.judgeURL) == "" {
		return fmt.Errorf("-judge-url cannot be empty")
	}
	if o.models == "" {
		return nil
	}
	if !explicit["efforts"] {
		o.efforts = cmp.Or(strings.TrimSpace(o.settings.Efforts), o.efforts)
	}
	if !explicit["rounds"] {
		return o.configuredRounds()
	}
	return nil
}

// configuredRounds accepts positive decimal repetition counts and keeps the default for blank values.
func (o *evaluation) configuredRounds() error {
	raw := strings.TrimSpace(o.settings.Rounds)
	if raw == "" {
		return nil
	}
	rounds, err := strconv.Atoi(raw)
	if err != nil || rounds < 1 {
		return fmt.Errorf("CRUMB_EVAL_ROUNDS must be a positive integer")
	}
	o.rounds = rounds
	return nil
}
