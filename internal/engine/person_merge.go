package engine

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

type WritableJobs interface {
	Writable(ctx context.Context, id string, actsFor jobs.ActsFor, action string) (jobstore.Job, error)
}

type JobSignals interface {
	Signal(ctx context.Context, jobID string, signal orchestrator.Signal) (jobstore.Job, error)
}

// PersonMerge merges the pull request of a job for a person.
type PersonMerge struct {
	Access WritableJobs
	Jobs   interface {
		StartedBy(ctx context.Context, jobID string) (jobs.ActsFor, error)
	}
	Runs interface {
		ForJob(ctx context.Context, jobID string) ([]runstore.Run, error)
	}
	People interface {
		Account(ctx context.Context, actsFor jobs.ActsFor, repo string) (forge.Account, error)
		Credit(ctx context.Context, actsFor jobs.ActsFor, repo string) (forge.Identity, error)
	}
	Forges  func() forge.Forges
	Signals JobSignals
	Log     io.Writer
}

// The forge must let actsFor write to the repository and say that the pull
// request meets the base branch's rules. Jidoka's own account can bypass a rule,
// and the person who merges cannot. An approval by whoever started the job does
// not count, since they had the change made.
// The job's workflow sees the merge and ends the job. It keeps nothing between
// calls, so any api replica answers it (ADR 0018).
func (m PersonMerge) Merge(ctx context.Context, id, by string, actsFor jobs.ActsFor) (jobstore.Job, error) {
	job, err := m.Access.Writable(ctx, id, actsFor, "merge a pull request")
	if err != nil {
		return jobstore.Job{}, err
	}
	if job.SentMerge != nil {
		if merged, landed, err := m.sentMergeLanded(ctx, job); err != nil || landed {
			return merged, err
		}
	}
	head, err := m.judgedHead(ctx, job)
	if err != nil {
		return jobstore.Job{}, err
	}
	host, repo, err := m.Forges().Resolve(job.Repo)
	if err != nil {
		return jobstore.Job{}, &RefusedError{Because: StateForbids, err: err}
	}
	pull := forge.PullOn(host, repo, job.PRNumber)
	pr, err := pull.Read(ctx)
	if err != nil {
		return jobstore.Job{}, forgeRefusal(pull, fmt.Sprintf("to read pull request #%d", job.PRNumber), err)
	}
	switch {
	case pr.State != forge.PROpen:
		return jobstore.Job{}, refused(StateForbids, "pull request #%d is %s already", job.PRNumber, pr.State)
	case pr.HeadSHA != head:
		return jobstore.Job{}, refused(StateForbids, "commits were pushed to pull request #%d after the merge gate judged it, so reply to the job or run it again to have them judged", job.PRNumber)
	}
	starter, err := m.starterAccount(ctx, job)
	if err != nil {
		return jobstore.Job{}, err
	}
	if err := rulesMet(ctx, pull, pr, starter); err != nil {
		return jobstore.Job{}, err
	}
	user, _ := actsFor.User()
	credit, err := m.People.Credit(ctx, actsFor, job.Repo)
	if err != nil {
		fmt.Fprintf(m.Log, "jidoka: job %s: its pull request will not name who merged it: %v\n", job.ID, err)
	}
	// A person who leaves the page must not cut off the merge, its read-back
	// or the record of who merged.
	merging, cancel := context.WithTimeout(context.WithoutCancel(ctx), mergeTimeout)
	defer cancel()
	sent := orchestrator.MergeSent{By: by, User: user, Login: credit.Name, Number: job.PRNumber, Head: head}
	if _, err := m.Signals.Signal(merging, id, sent); err != nil {
		return jobstore.Job{}, err
	}
	if _, err := pull.Merge(merging, head); err != nil {
		return jobstore.Job{}, forgeRefusal(pull, fmt.Sprintf("to merge pull request #%d", job.PRNumber), err)
	}
	return m.Signals.Signal(merging, id, orchestrator.Merged{By: by, User: user, Login: credit.Name, Number: job.PRNumber, Head: head})
}

const mergeTimeout = 2 * time.Minute

// sentMergeLanded signals Merged for the merge that a person sent from Jidoka
// earlier, when the forge merged it at that head and lost its answer.
func (m PersonMerge) sentMergeLanded(ctx context.Context, job jobstore.Job) (jobstore.Job, bool, error) {
	host, repo, err := m.Forges().Resolve(job.Repo)
	if err != nil {
		return jobstore.Job{}, false, &RefusedError{Because: StateForbids, err: err}
	}
	pull := forge.PullOn(host, repo, job.PRNumber)
	pr, err := pull.Read(ctx)
	if err != nil {
		return jobstore.Job{}, false, forgeRefusal(pull, fmt.Sprintf("to read pull request #%d", job.PRNumber), err)
	}
	sent := job.SentMerge
	if pr.State != forge.PRMerged || pr.HeadSHA != sent.Head {
		return jobstore.Job{}, false, nil
	}
	merged, err := m.Signals.Signal(ctx, job.ID, orchestrator.Merged{By: sent.By, User: sent.User, Login: sent.Login, Number: job.PRNumber, Head: sent.Head})
	return merged, true, err
}

func (m PersonMerge) starterAccount(ctx context.Context, job jobstore.Job) (forge.Account, error) {
	starter, err := m.Jobs.StartedBy(ctx, job.ID)
	if err != nil {
		return forge.Account{}, err
	}
	return m.People.Account(ctx, starter, job.Repo)
}

// rulesMet asks the forge for its merge state and for the rules that are not
// met. A forge need not say whether its merge state leaves out a rule that the
// account that asks can bypass.
func rulesMet(ctx context.Context, pull forge.Pull, pr forge.PullRequest, starter forge.Account) error {
	refuse := func(why string) error {
		return refused(StateForbids, "pull request #%d cannot merge yet: %s", pr.Number, why)
	}
	switch pr.MergeState {
	case forge.MergeReady:
	case forge.MergeUnknown:
		return refused(ForgeSilent, "%s has not worked out yet whether pull request #%d can merge, so try again", pull.Name(), pr.Number)
	case forge.MergeBehind:
		return refuse("its branch is behind the base branch")
	case forge.MergeConflicting:
		return refuse("it conflicts with the base branch")
	default:
		return refuse("the base branch's rules are not met, such as a required review or check")
	}
	unmet, err := pull.UnmetRules(ctx, starter)
	if err != nil {
		return forgeRefusal(pull, fmt.Sprintf("to say whether pull request #%d meets the base branch's rules", pr.Number), err)
	}
	if len(unmet) > 0 {
		return refuse(strings.Join(unmet, ", "))
	}
	return nil
}

func (m PersonMerge) judgedHead(ctx context.Context, job jobstore.Job) (string, error) {
	refuse := func(format string, args ...any) (string, error) {
		return "", refused(StateForbids, format, args...)
	}
	switch {
	case job.Eval:
		return refuse("an eval job's pull request is never merged")
	case job.State != jobs.PRReady || job.PRNumber == 0:
		return refuse("job %s has no pull request that waits for a person", job.ID)
	case WaitsForChecks(job):
		return refuse("pull request #%d waits for its checks, and Jidoka merges it once they pass", job.PRNumber)
	case job.MergeGateDecision == "":
		return refuse("the merge gate did not judge pull request #%d, so merge it on the forge", job.PRNumber)
	}
	history, err := m.Runs.ForJob(ctx, job.ID)
	if err != nil {
		return "", err
	}
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Head != "" {
			return history[i].Head, nil
		}
	}
	return refuse("the merge gate did not judge pull request #%d, so merge it on the forge", job.PRNumber)
}

func forgeRefusal(pull forge.Pull, asked string, err error) error {
	if forge.IsTransient(err) {
		return refused(ForgeSilent, "%s could not be reached %s, so try again: %w", pull.Name(), asked, err)
	}
	return refused(StateForbids, "%s refused %s: %w", pull.Name(), asked, err)
}
