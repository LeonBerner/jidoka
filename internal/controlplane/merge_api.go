package controlplane

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
)

func (a jobAPI) MergePullRequest(ctx context.Context, request *connect.Request[jidokav1.MergePullRequestRequest]) (*connect.Response[jidokav1.MergePullRequestResponse], error) {
	s := a.server
	caller, _ := principalFromContext(ctx)
	id := request.Msg.GetJobId()
	actsFor, err := s.actsFor(ctx)
	if err != nil {
		return nil, apiError(err)
	}
	record, err := s.mergePullRequest(ctx, id, caller.Name, actsFor)
	if err != nil {
		return nil, lookupError("job", id, err)
	}
	s.auditAPI(ctx, request, "job.merged", record.ID, slog.Int("pull_request", record.PRNumber))
	job, err := s.jobFor(ctx, record)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.MergePullRequestResponse{Job: job}), nil
}

// mergePullRequest merges the pull request of a job that waits for a person,
// with Jidoka's token, at the head the merge gate judged, and records that by,
// who is actsFor, merged it. The forge must let them write to the repository, and
// say that the pull request meets the base branch's rules: Jidoka's own account
// may be let past them, and the person merging is not. An approval by whoever
// started the job counts for none of them, since they had the change made. It
// decides nothing about the job: the job's workflow sees the merge and ends the
// job, as after a merge on the forge, so reviews, on_merge triggers and lessons
// work as they do then. It keeps nothing between calls, so any api replica
// answers it (ADR 0018).
func (s *Server) mergePullRequest(ctx context.Context, id, by string, actsFor jobs.ActsFor) (jobstore.Job, error) {
	job, err := s.store.Job(ctx, id)
	if err != nil {
		return jobstore.Job{}, err
	}
	if err := s.access.Check(ctx, access.Request{ActsFor: actsFor, Repo: job.Repo, Action: "merge a pull request", Target: job.ID}); err != nil {
		return jobstore.Job{}, err
	}
	head, err := s.judgedHead(ctx, job)
	if err != nil {
		return jobstore.Job{}, err
	}
	host, repo, err := s.state().forges.Resolve(job.Repo)
	if err != nil {
		return jobstore.Job{}, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	pull := forge.PullOn(host, repo, job.PRNumber)
	pr, err := pull.Read(ctx)
	if err != nil {
		return jobstore.Job{}, forgeRefusal(pull, fmt.Sprintf("to read pull request #%d", job.PRNumber), err)
	}
	switch {
	case pr.State != forge.PROpen:
		return jobstore.Job{}, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("pull request #%d is %s already", job.PRNumber, pr.State))
	case pr.HeadSHA != head:
		return jobstore.Job{}, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("commits were pushed to pull request #%d after the merge gate judged it, so reply to the job or run it again to have them judged", job.PRNumber))
	}
	starter, err := s.starterAccount(ctx, job)
	if err != nil {
		return jobstore.Job{}, err
	}
	if err := rulesMet(ctx, pull, pr, starter); err != nil {
		return jobstore.Job{}, err
	}
	user, _ := actsFor.User()
	credit, err := s.access.Credit(ctx, actsFor, job.Repo)
	if err != nil {
		fmt.Fprintf(s.log, "jidoka: job %s: its pull request will not name who merged it: %v\n", job.ID, err)
	}
	if _, err := pull.Merge(ctx, head); err != nil {
		return jobstore.Job{}, forgeRefusal(pull, fmt.Sprintf("to merge pull request #%d", job.PRNumber), err)
	}
	return s.orchestrator.Signal(ctx, id, orchestrator.Merged{By: by, User: user, Login: credit.Name, Number: job.PRNumber, Head: head})
}

// starterAccount is the account, on the forge of a job's repository, of the
// person who started it.
func (s *Server) starterAccount(ctx context.Context, job jobstore.Job) (forge.Account, error) {
	starter, err := s.store.StartedBy(ctx, job.ID)
	if err != nil {
		return forge.Account{}, err
	}
	return s.access.Account(ctx, starter, job.Repo)
}

// rulesMet refuses a pull request the base branch's rules hold back, such as for
// a required review or check. The forge is asked twice, by its merge state and by
// the rules it says are not met, because a forge need not say whether its merge
// state leaves out a rule the account that asks may bypass.
func rulesMet(ctx context.Context, pull forge.Pull, pr forge.PullRequest, starter forge.Account) error {
	refuse := func(why string) error {
		return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("pull request #%d cannot merge yet: %s", pr.Number, why))
	}
	switch pr.MergeState {
	case forge.MergeReady:
	case forge.MergeUnknown:
		return connect.NewError(connect.CodeUnavailable, fmt.Errorf("%s has not worked out yet whether pull request #%d can merge, so try again", pull.Name(), pr.Number))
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

// judgedHead is the commit a person may merge a job's pull request at: the head
// the job's last merge gate run judged. The watch of a held pull request names
// the same head, but only while its checks run. A pull request that does not
// wait for a person, or that no merge gate judged, is refused.
func (s *Server) judgedHead(ctx context.Context, job jobstore.Job) (string, error) {
	refuse := func(format string, args ...any) (string, error) {
		return "", connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(format, args...))
	}
	switch {
	case job.Eval:
		return refuse("an eval job's pull request is never merged")
	case job.State != jobs.PRReady || job.PRNumber == 0:
		return refuse("job %s has no pull request that waits for a person", job.ID)
	case isWaitingForCI(job):
		return refuse("pull request #%d waits for its checks, and Jidoka merges it once they pass", job.PRNumber)
	case job.MergeGateDecision == "":
		return refuse("the merge gate did not judge pull request #%d, so merge it on the forge", job.PRNumber)
	}
	history, err := s.runs.ForJob(ctx, job.ID)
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

// forgeRefusal is a forge's failure to do what was asked, as the API answers
// it: UNAVAILABLE when asking again may work, and otherwise FAILED_PRECONDITION
// with the forge's reason, such as a required review or a branch protection
// rule.
func forgeRefusal(pull forge.Pull, asked string, err error) error {
	if forge.IsTransient(err) {
		return connect.NewError(connect.CodeUnavailable, fmt.Errorf("%s could not be reached %s, so try again: %w", pull.Name(), asked, err))
	}
	return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("%s refused %s: %w", pull.Name(), asked, err))
}

// holdOf is why a job's pull request waits for a person, or "" when it does
// not wait for one. It is the last thing Jidoka said on the job: what the run
// that handed the pull request over, or a later look at its checks, said when
// it left the pull request open. A run's report starts with its outcome, which
// is cut.
func holdOf(job jobstore.Job, entries []jobstore.Entry) string {
	if job.State != jobs.PRReady || isWaitingForCI(job) {
		return ""
	}
	for i := len(entries) - 1; i >= 0; i-- {
		switch entries[i].Kind {
		case jobstore.EntryMessage:
			return entries[i].Body
		case jobstore.EntryReport:
			if _, summary, found := strings.Cut(entries[i].Body, ": "); found {
				return summary
			}
			return entries[i].Body
		}
	}
	return ""
}
