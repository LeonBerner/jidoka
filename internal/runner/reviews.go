package runner

import (
	"context"
	"slices"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// maxReviewText caps each text of a review a run reports, in bytes.
const maxReviewText = 2 << 10

// reviewLog follows the reviews a run's steps leave in review.json. Steps
// overwrite that file, and the head a review judged moves on once a reviser
// commits, so it looks after every step.
type reviewLog struct {
	workspace Workspace
	reviews   []loggedReview
}

type loggedReview struct {
	runnerv1.Review
	// reported is false for a review that came with a checkpoint: the run that
	// saved it reported it, so this run does so only once its marks change.
	reported bool
}

func (l *reviewLog) stepEnded(step string) { l.look(step, true) }

func (l *reviewLog) restored() { l.look("", false) }

// look adds the reviews that are new since the last look. The same review with
// other marks is the one the log has, so it keeps its step and head.
func (l *reviewLog) look(step string, stepEnded bool) {
	var seen []int
	for _, name := range []string{ship.FirstReviewFile, ship.ReviewFile} {
		body, err := readControlBytes(l.workspace.Control, name, maxControlFile)
		if err != nil || body == nil {
			continue
		}
		parsed, err := ship.ParseReview(body)
		if err != nil {
			continue
		}
		found := runnerv1.Review{Step: step, Verdict: parsed.Verdict, Summary: parsed.Summary, Findings: parsed.Findings}
		known := -1
		for index, logged := range l.reviews {
			if !slices.Contains(seen, index) && logged.Same(found) {
				known = index
				break
			}
		}
		if known >= 0 {
			seen = append(seen, known)
			logged := &l.reviews[known]
			if !slices.Equal(logged.Findings, found.Findings) {
				logged.Findings, logged.reported = found.Findings, true
				if logged.Step == "" {
					logged.Step = step
				}
			}
			continue
		}
		// A first review the log never saw judged a head that may be gone.
		if stepEnded && name == ship.ReviewFile {
			found.Head = workspaceHead(l.workspace)
		}
		seen = append(seen, len(l.reviews))
		l.reviews = append(l.reviews, loggedReview{Review: found, reported: stepEnded})
	}
}

// report is what the run reports of its reviews. It masks each text before it
// cuts it, so no part of a secret is left at the cut.
func (l *reviewLog) report(secrets []string) []runnerv1.Review {
	quote := func(text string) string {
		return runnerv1.Quote(runnerv1.MaskSecrets(text, secrets...), maxReviewText)
	}
	var reviews []runnerv1.Review
	for _, logged := range l.reviews {
		if !logged.reported {
			continue
		}
		review := logged.Review
		review.Summary = quote(review.Summary)
		review.Findings = slices.Clone(review.Findings)
		for index := range review.Findings {
			finding := &review.Findings[index]
			finding.File, finding.Text, finding.Reason = quote(finding.File), quote(finding.Text), quote(finding.Reason)
		}
		reviews = append(reviews, review)
	}
	return runnerv1.FitReviews(reviews)
}

// workspaceHead is the commit the workspace has checked out, or empty when
// git cannot say.
func workspaceHead(workspace Workspace) string {
	ctx, cancel := context.WithTimeout(context.Background(), checkpointCommandTimeout)
	defer cancel()
	head, err := openWorkspaceGit(ctx, workspace).output(ctx, "rev-parse", "--verify", "HEAD")
	if err != nil || runnerv1.ValidateHeadSHA(head) != nil {
		return ""
	}
	return head
}
