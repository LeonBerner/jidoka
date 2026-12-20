package jobstore

import (
	"context"
	"strconv"
	"strings"
)

// DeliverWork looks, after a linked job's pull request merged, whether that was
// the last part of its work. Then it owes the work's issue one comment with
// every pull request. Its payload is a WorkMerged.
const DeliverWork = "work"

// WorkMerged names the linked job whose pull request merged.
type WorkMerged struct {
	Job string `json:"job"`
}

// workMerged is the row a linked job owes when its pull request merges. A merge
// is seen once, and its key keeps a second sight from owing another.
func workMerged(job Job) outbound {
	return outbound{kind: DeliverWork, key: DeliverWork + ":" + job.ID, payload: WorkMerged{Job: job.ID}}
}

// ForgeIssue is the issue on a forge that job works on, by its repository and
// number, or false when it works on none there. Such an issue is an issue
// number, or a tracker's issue that a forge holds, as a github or forgejo key
// names it. An
// eval job works on none.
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

// OwesTriggers says a linked job that job started is still to start: an outbox
// row that starts one is not delivered yet.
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
