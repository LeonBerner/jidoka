package engine

import (
	"context"
	"maps"
	"slices"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// withReviewHistory adds to a run's files what the runs of its job before it
// reported of their reviews, when they reported any. A merge gate run gets it
// too: its own review still gives the only verdict the merge reads (ADR 0025).
func (e *Engine) withReviewHistory(ctx context.Context, files map[string]string, jobID string) (map[string]string, error) {
	byRun, err := e.Runs.Reviews(ctx, jobID)
	if err != nil {
		return nil, err
	}
	history := reviewHistory(byRun)
	if len(history) == 0 {
		return files, nil
	}
	body, err := runnerv1.ReviewsJSON(history)
	if err != nil {
		return nil, err
	}
	files = maps.Clone(files)
	if files == nil {
		files = map[string]string{}
	}
	files[runnerv1.ReviewHistoryFile] = string(body)
	return files, nil
}

// reviewHistory joins the reviews of a job's runs, oldest first. A run that
// resumed from a checkpoint reports a review of the run before it again, with
// no head, when it marked that review's findings. Those marks go on the review
// that names its head.
func reviewHistory(byRun [][]runnerv1.Review) []runnerv1.Review {
	var history []runnerv1.Review
	for _, reviews := range byRun {
		earlier := len(history)
		for _, review := range reviews {
			if review.Head == "" {
				if at := slices.IndexFunc(history[:earlier], review.Same); at >= 0 {
					history[at].Findings = review.Findings
					continue
				}
			}
			history = append(history, review)
		}
	}
	return runnerv1.FitReviews(history)
}
