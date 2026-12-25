package engine

import (
	"context"
	"maps"
	"slices"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

// A merge gate run gets the review history too: its own review still gives the
// only verdict the merge reads (ADR 0025).
func (e *Engine) withReviewHistory(ctx context.Context, files map[string]string, jobID string) (map[string]string, error) {
	byRun, err := e.Store.RunReviews(ctx, jobID)
	if err != nil {
		return nil, err
	}
	history := reviewHistory(byRun)
	if len(history) == 0 {
		return files, nil
	}
	body, err := contract.ReviewsJSON(history)
	if err != nil {
		return nil, err
	}
	files = maps.Clone(files)
	if files == nil {
		files = map[string]string{}
	}
	files[contract.ReviewHistoryFile] = string(body)
	return files, nil
}

// A resumed run reports the review of the run before it again, with no head,
// when it marked that review's findings.
func reviewHistory(byRun [][]runnerv1.Review) []runnerv1.Review {
	var history []runnerv1.Review
	for _, reviews := range byRun {
		earlier := len(history)
		for _, review := range reviews {
			if review.Head == "" {
				if at := slices.IndexFunc(history[:earlier], func(one runnerv1.Review) bool { return contract.SameReview(one, review) }); at >= 0 {
					history[at].Findings = review.Findings
					continue
				}
			}
			history = append(history, review)
		}
	}
	return contract.FitReviews(history)
}
