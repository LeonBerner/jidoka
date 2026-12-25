package controlplane

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
)

func (a jobAPI) MergePullRequest(ctx context.Context, request *connect.Request[jidokav1.MergePullRequestRequest]) (*connect.Response[jidokav1.MergePullRequestResponse], error) {
	s := a.server
	caller, _ := apicall.CallerFrom(ctx)
	id := request.Msg.GetJobId()
	actsFor, err := s.callers.ActsFor(ctx)
	if err != nil {
		return nil, apicall.Error(err)
	}
	record, err := s.mergePullRequest(ctx, id, caller.Name, actsFor)
	if err != nil {
		return nil, apicall.LookupError("job", id, err)
	}
	s.auditLog.Succeeded(ctx, request, "job.merged", record.ID, slog.Int("pull_request", record.PRNumber))
	job, err := s.jobFor(ctx, record)
	if err != nil {
		return nil, apicall.Error(err)
	}
	return connect.NewResponse(&jidokav1.MergePullRequestResponse{Job: job}), nil
}

// The forge must let actsFor write to the repository and say that the pull
// request meets the base branch's rules. Jidoka's own account can bypass a rule,
// and the person who merges cannot. An approval by whoever started the job does
// not count, since they had the change made.
// The job's workflow sees the merge and ends the job. It keeps nothing between
// calls, so any api replica answers it (ADR 0018).
func (s *Server) mergePullRequest(ctx context.Context, id, by string, actsFor jobs.ActsFor) (jobstore.Job, error) {
	job, err := s.callers.WritableJob(ctx, id, actsFor, "merge a pull request")
	if err != nil {
		return jobstore.Job{}, err
	}
	if job.SentMerge != nil {
		if merged, landed, err := s.sentMergeLanded(ctx, job); err != nil || landed {
			return merged, err
		}
	}
	head, err := s.judgedHead(ctx, job)
	if err != nil {
		return jobstore.Job{}, err
	}
	host, repo, err := s.state().live.Forges.Resolve(job.Repo)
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
	// A person who leaves the page must not cut off the merge, its read-back
	// or the record of who merged.
	merging, cancel := context.WithTimeout(context.WithoutCancel(ctx), mergeTimeout)
	defer cancel()
	sent := orchestrator.MergeSent{By: by, User: user, Login: credit.Name, Number: job.PRNumber, Head: head}
	if _, err := s.orchestrator.Signal(merging, id, sent); err != nil {
		return jobstore.Job{}, err
	}
	if _, err := pull.Merge(merging, head); err != nil {
		return jobstore.Job{}, forgeRefusal(pull, fmt.Sprintf("to merge pull request #%d", job.PRNumber), err)
	}
	return s.orchestrator.Signal(merging, id, orchestrator.Merged{By: by, User: user, Login: credit.Name, Number: job.PRNumber, Head: head})
}

const mergeTimeout = 2 * time.Minute

// sentMergeLanded signals Merged for the merge that a person sent from Jidoka
// earlier, when the forge merged it at that head and lost its answer.
func (s *Server) sentMergeLanded(ctx context.Context, job jobstore.Job) (jobstore.Job, bool, error) {
	host, repo, err := s.state().live.Forges.Resolve(job.Repo)
	if err != nil {
		return jobstore.Job{}, false, connect.NewError(connect.CodeFailedPrecondition, err)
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
	merged, err := s.orchestrator.Signal(ctx, job.ID, orchestrator.Merged{By: sent.By, User: sent.User, Login: sent.Login, Number: job.PRNumber, Head: sent.Head})
	return merged, true, err
}

func (s *Server) starterAccount(ctx context.Context, job jobstore.Job) (forge.Account, error) {
	starter, err := s.store.StartedBy(ctx, job.ID)
	if err != nil {
		return forge.Account{}, err
	}
	return s.access.Account(ctx, starter, job.Repo)
}

// rulesMet asks the forge for its merge state and for the rules that are not
// met. A forge need not say whether its merge state leaves out a rule that the
// account that asks can bypass.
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

func forgeRefusal(pull forge.Pull, asked string, err error) error {
	if forge.IsTransient(err) {
		return connect.NewError(connect.CodeUnavailable, fmt.Errorf("%s could not be reached %s, so try again: %w", pull.Name(), asked, err))
	}
	return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("%s refused %s: %w", pull.Name(), asked, err))
}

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
