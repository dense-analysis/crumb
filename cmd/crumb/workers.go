package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"sync"

	"github.com/dense-analysis/crumb/internal/review"
	"github.com/dense-analysis/crumb/internal/usage"
)

const batchBytesLimit = 14000
const batchPartsLimit = 8

// Keep all hunks of each file on one worker. Shared binding, earlier preview
// and syntax state must advance in source order, even across batch boundaries.
func partitionFiles(files []review.File, jobs int, reused reusedHunks) [][]review.File {
	if len(files) == 0 {
		return nil
	}
	// Keep requests with a common prompt together. Only the work list is
	// reordered. Hunks are still written into the original patch in place.
	files = slices.Clone(files)
	class := func(f review.File) int {
		if f.OldPath != "" {
			return 2
		}
		if review.IsDocumentation(f.Path()) {
			return 0
		}
		switch path.Ext(f.Path()) {
		case ".go", ".js", ".jsx", ".ts", ".tsx", ".cjs", ".mjs", ".rs", ".py":
			return 1
		}
		return 2
	}
	slices.SortStableFunc(files, func(a, b review.File) int { return cmp.Compare(class(a), class(b)) })
	if jobs <= 1 {
		return [][]review.File{files}
	}
	sizes := make([]int, len(files))
	total := 0
	for i, f := range files {
		for _, chunk := range reused.work(f) {
			h := chunk.work
			size := len(f.Path()) + len(h.Header) + 64
			for _, line := range h.Blocks[0].Lines {
				size += len(line.Text) + 8
			}
			sizes[i] += size
		}
		total += sizes[i]
	}
	jobs = min(jobs, len(files), max(1, (total+batchBytesLimit-1)/batchBytesLimit))
	groups := make([][]review.File, jobs)
	load := make([]int, jobs)
	for i, f := range files {
		lane := slices.Index(load, slices.Min(load))
		groups[lane] = append(groups[lane], f)
		load[lane] += sizes[i]
	}
	return groups
}

// gaps counts changed code still visible after coverage checks.
type gaps struct {
	rows     int // Number of changed rows left visible.
	sections int // Number of visible sections containing those changes.
}

// summarizeFiles fills pending hunks, adds worker usage to the client and reports coverage or
// failure.
func summarizeFiles(ctx context.Context, client *modelClient, files []review.File) (review.Status, string, error) {
	groups := partitionFiles(files, client.jobs, client.reused)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var hub *socketHub
	if len(groups) > 1 && client.useWebSocket {
		hub = newSocketHub(len(groups))
		defer hub.close()
	}
	var wg sync.WaitGroup
	counts := make([]gaps, len(groups))
	totals := make([]usage.Totals, len(groups))
	for i, group := range groups {
		wg.Go(func() {
			worker := *client
			worker.worker = i
			worker.usage = usage.Totals{}
			worker.socket = responseSocket{hub: hub}
			defer worker.socket.close()
			var err error
			counts[i], err = summarizeLane(ctx, &worker, group)
			totals[i] = worker.usage
			if err != nil {
				cancel(err)
			}
		})
	}
	wg.Wait()
	open := client.reused.gaps()
	for i, stat := range counts {
		client.usage.Add(totals[i])
		open.rows += stat.rows
		open.sections += stat.sections
	}
	if problem := context.Cause(ctx); problem != nil {
		notice, err := generationFailure(problem)
		return review.Incomplete, notice, err
	}
	return review.Complete, open.notice(), nil
}

// generationFailure returns fatal failures directly and reports recoverable ones on the review.
func generationFailure(problem error) (string, error) {
	_, credential := errors.AsType[*credentialError](problem)
	if credential || errors.Is(problem, errWebSocketRequired) ||
		errors.Is(problem, context.Canceled) || errors.Is(problem, context.DeadlineExceeded) {
		return "", problem
	}
	return fmt.Sprintf("Brief generation stopped: %v. The affected sections show the original diff.", problem), nil
}

// notice returns a coverage message or an empty string if no changed rows remain uncovered.
func (open gaps) notice() string {
	if open.rows == 0 {
		return ""
	}
	return fmt.Sprintf("%d changed %s remain visible in %d %s after coverage checks.",
		open.rows, review.Plural(open.rows, "row", "rows"),
		open.sections, review.Plural(open.sections, "section", "sections"))
}
