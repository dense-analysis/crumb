package main

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/dense-analysis/crumb/internal/review"
	"github.com/dense-analysis/crumb/internal/usage"
)

// contexts returns one nonblank preview per folded change in display order.
func contexts(r review.Review) []string {
	var previews []string
	for _, file := range r.Files {
		for _, s := range file.Sections() {
			if s.IsBrief && strings.TrimSpace(s.Label) != "" && hasChanges(s) {
				previews = append(previews, s.Label)
			}
		}
	}
	return previews
}

// hasChanges excludes folds over unchanged context alone.
func hasChanges(s review.Section) bool {
	for _, segment := range s.Segments {
		for _, row := range segment.Lines {
			if row.Changed() {
				return true
			}
		}
	}
	return false
}

// averagePrecision averages precision at useful preview ranks and returns zero when none are useful.
func averagePrecision(relevant []bool) float64 {
	var hits, sum float64
	for i, useful := range relevant {
		if useful {
			hits++
			sum += hits / float64(i+1)
		}
	}
	return sum / (hits + 1e-10)
}

// cosine returns the signed similarity of two nonzero embeddings or rejects an undefined score.
func cosine(a, b []float32) (float64, error) {
	if len(a) != len(b) {
		return 0, fmt.Errorf("embedding dimensions differ")
	}
	dot, aa, bb := cosineProducts(a, b)
	norm := math.Sqrt(aa) * math.Sqrt(bb)
	if norm == 0 || math.IsNaN(norm) || math.IsInf(norm, 0) {
		return 0, fmt.Errorf("zero or non-finite embedding")
	}
	return max(-1, min(1, dot/norm)), nil
}

// scalarProducts returns the dot product and squared lengths of two equal-sized vectors.
func scalarProducts(a, b []float32) (dot, aa, bb float64) {
	for i := range a {
		x, y := float64(a[i]), float64(b[i])
		dot += x * y
		aa += x * x
		bb += y * y
	}
	return dot, aa, bb
}

// metrics shares the local embedding runtime and independent judge across trials.
type metrics struct {
	embed *embeddings  // Persistent vectors and a lazily loaded ONNX session.
	judge *judgeClient // Explicitly selected Chat Completions grader.
}

// configureMetrics validates the judge and prepares the local cache before grading.
func (o *evaluation) configureMetrics() error {
	judge, err := newJudge(o.judge, o.judgeURL, o.settings)
	if err != nil {
		return err
	}
	embed, err := newEmbeddings()
	if err != nil {
		return fmt.Errorf("local embeddings: %w", err)
	}
	o.metrics = metrics{embed: embed, judge: judge}
	o.Embedding = embeddingVersion
	o.Judge = o.judge
	o.Rubric = judge.rubric()
	return nil
}

// similarity embeds each complete summary once and compares the two vectors.
func (m metrics) similarity(ctx context.Context, reference, answer string) (float64, error) {
	want, err := m.embed.vector(ctx, reference)
	if err != nil {
		return 0, err
	}
	got, err := m.embed.vector(ctx, answer)
	if err != nil {
		return 0, err
	}
	return cosine(want, got)
}

// assess publishes quality only after all three metrics succeed for the same sample.
func (m metrics) assess(ctx context.Context, p *point, got []string) error {
	if len(got) == 0 || p.want == "" {
		return fmt.Errorf("context metrics require nonempty candidate and reference summaries")
	}
	sim, err := m.similarity(ctx, p.want, strings.Join(got, "\n"))
	if err != nil {
		return fmt.Errorf("local embeddings: %w", err)
	}
	p.JudgeUsage = &usage.Totals{}
	precision, recall, err := m.judge.grade(ctx, p.reference, got, p.JudgeUsage)
	if err != nil {
		return err
	}
	distance := 1 - sim
	p.Distance = &distance
	p.Quality = &Quality{Similarity: sim, Precision: precision, Recall: recall}
	return nil
}
