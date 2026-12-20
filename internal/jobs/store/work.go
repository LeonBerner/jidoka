package jobstore

import (
	"context"
	"strconv"
	"strings"
)

// DeliverWork carries a WorkMerged.
const DeliverWork = "work"

type WorkMerged struct {
	Job string `json:"job"`
}

// The key of workMerged keeps a second sight of a merge from owing another row.
func workMerged(job Job) outbound {
	return outbound{kind: DeliverWork, key: DeliverWork + ":" + job.ID, payload: WorkMerged{Job: job.ID}}
}

// An eval job works on no ForgeIssue.
func (s *Store) ForgeIssue(ctx context.Context, job Job) (string, int, bool, error) {
	switch {
	case job.Eval:
		return "", 0, false, nil
	case job.IssueNumber > 0:
		return job.Repo, job.IssueNumber, true, nil
	case !fromTracker(job.Origin) || job.Origin != job.Source:
		return "", 0, false, nil
	}
	key, err := s.RequestKey(ctx, job.ID)
	if err != nil {
		return "", 0, false, err
	}
	issue, _ := strings.CutPrefix(key, job.Source+":")
	repo, number, found := strings.Cut(issue, "#")
	parsed, err := strconv.Atoi(number)
	if !found || repo == "" || err != nil || parsed <= 0 {
		return "", 0, false, nil
	}
	return repo, parsed, true, nil
}

func (s *Store) OwesTriggers(ctx context.Context, jobID string) (bool, error) {
	deliveries, err := s.Deliveries(ctx, jobID)
	if err != nil {
		return false, err
	}
	for _, delivery := range deliveries {
		if delivery.Kind == DeliverTrigger && delivery.DeliveredAt == nil {
			return true, nil
		}
	}
	return false, nil
}

// OweComment owes a comment on an issue for job, with its own key: a second
// call with the same key owes nothing more.
func (s *Store) OweComment(ctx context.Context, jobID, key string, message IssueMessage) error {
	err := s.inTx(ctx, func(tx transaction) error {
		return writeOutbox(ctx, tx, jobID, []outbound{{kind: DeliverMessage, key: key, payload: message}}, s.now())
	})
	if err == nil && s.onChange != nil {
		s.onChange(jobID, "")
	}
	return err
}
