package runner

import (
	"context"
	"slices"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/platform/mask"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

const maxReviewText = 2 << 10

// Steps overwrite review.json, and the head a review judged moves on once a
// reviser commits, so the log looks after every step.
type reviewLog struct {
	workspace Workspace
	reviews   []loggedReview
}

type loggedReview struct {
	runnerv1.Review
	// reported is false for a review that came with a checkpoint. The run that
	// saved it reported it, so this run does so only once its marks change.
	reported bool
}

func (l *reviewLog) stepEnded(step string) { l.look(step, true) }

func (l *reviewLog) restored() { l.look("", false) }

func (l *reviewLog) look(step string, stepEnded bool) {
	var seen []int
	for _, name := range []string{contract.FirstReviewFile, contract.ReviewFile} {
		body, err := readControlBytes(l.workspace.Control, name, maxControlFile)
		if err != nil || body == nil {
			continue
		}
		parsed, err := contract.ParseReview(body)
		if err != nil {
			continue
		}
		found := runnerv1.Review{Step: step, Verdict: parsed.Verdict, Summary: parsed.Summary, Findings: parsed.Findings}
		known := -1
		for index, logged := range l.reviews {
			if !slices.Contains(seen, index) && contract.SameReview(logged.Review, found) {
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
		if stepEnded && name == contract.ReviewFile {
			found.Head = workspaceHead(l.workspace)
		}
		seen = append(seen, len(l.reviews))
		l.reviews = append(l.reviews, loggedReview{Review: found, reported: stepEnded})
	}
}

// Each text is masked before it is cut, so no part of a secret is left at the
// cut.
func (l *reviewLog) report(secrets []string) []runnerv1.Review {
	quote := func(text string) string {
		return mask.Quote(mask.MaskSecrets(text, secrets...), maxReviewText)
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
	return contract.FitReviews(reviews)
}

func workspaceHead(workspace Workspace) string {
	ctx, cancel := context.WithTimeout(context.Background(), checkpointCommandTimeout)
	defer cancel()
	head, err := openWorkspaceGit(ctx, workspace).output(ctx, "rev-parse", "--verify", "HEAD")
	if err != nil || runnerv1.ValidateHeadSHA(head) != nil {
		return ""
	}
	return head
}
