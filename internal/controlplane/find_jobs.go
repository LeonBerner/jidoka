package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/forge"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

const (
	maxFindCommits      = 100
	maxFoundRequestSize = 4096
)

func (a jobAPI) FindJobsByCommit(ctx context.Context, request *connect.Request[jidokav1.FindJobsByCommitRequest]) (*connect.Response[jidokav1.FindJobsByCommitResponse], error) {
	repo, err := forge.ParseRepo(request.Msg.Repository)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("repository: %w", err))
	}
	if sent := len(request.Msg.Commits); sent == 0 || sent > maxFindCommits {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("commits: send from 1 to %d commits", maxFindCommits))
	}
	var commits []string
	for _, commit := range request.Msg.Commits {
		if !runnerv1.IsFullCommitSHA(commit) {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("commits: %q is not a full commit SHA", commit))
		}
		if !slices.Contains(commits, commit) {
			commits = append(commits, commit)
		}
	}
	if err := a.hasReadableJob(ctx, repo); err != nil {
		return nil, err
	}
	merged, err := a.mergedPRs(ctx, repo, commits)
	if err != nil {
		return nil, err
	}
	var numbers []int
	for _, found := range merged {
		numbers = append(numbers, found...)
	}
	slices.Sort(numbers)
	records, err := a.store.JobsOfPRs(ctx, repo.String(), slices.Compact(numbers))
	if err != nil {
		return nil, apicall.Error(err)
	}

	response := &jidokav1.FindJobsByCommitResponse{}
	for _, commit := range commits {
		jobs := &jidokav1.CommitJobs{Commit: commit}
		for _, number := range merged[commit] {
			for _, record := range records {
				if record.PRNumber == number || record.PreviousPRNumber == number {
					jobs.PullRequests = append(jobs.PullRequests, &jidokav1.JobPullRequest{JobId: record.ID, Number: int32(number), Url: a.current.Settings().Forges.PRURL(record.Repo, number)})
				}
			}
		}
		response.Commits = append(response.Commits, jobs)
	}
	for _, record := range records {
		found, err := a.foundJob(ctx, record)
		if err != nil {
			return nil, apicall.Error(err)
		}
		response.Jobs = append(response.Jobs, found)
	}
	return connect.NewResponse(response), nil
}

// hasReadableJob answers in the same way for a repository with no job and for
// one that the caller may not read. A forge that gives no answer is an error,
// because a caller would take an empty answer for no job.
func (a jobAPI) hasReadableJob(ctx context.Context, repo forge.RepoRef) error {
	stored, err := a.store.Repos(ctx)
	if err != nil {
		return apicall.Error(err)
	}
	at := slices.IndexFunc(stored, func(name string) bool { return strings.EqualFold(name, repo.String()) })
	if at >= 0 {
		may, err := a.callers.MayRead(ctx, stored[at])
		if err != nil {
			return err
		}
		if may {
			return nil
		}
	}
	return connect.NewError(connect.CodeNotFound, errors.New("the repository has no job that you can read"))
}

func (a jobAPI) mergedPRs(ctx context.Context, repo forge.RepoRef, commits []string) (map[string][]int, error) {
	host, ref, err := a.current.Settings().Forges.Resolve(repo.String())
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	merged, err := host.MergedPRs(ctx, ref, commits)
	switch {
	case forge.IsTransient(err):
		return nil, connect.NewError(connect.CodeUnavailable, fmt.Errorf("%s could not be reached to find the pull requests of the commits, so try again: %w", repo.Host, err))
	case err != nil:
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("%s refused to find the pull requests of the commits: %w", repo.Host, err))
	}
	return merged, nil
}

func (v jobViews) foundJob(ctx context.Context, record jobstore.Job) (*jidokav1.FoundJob, error) {
	history, err := v.runs.ForJob(ctx, record.ID)
	if err != nil {
		return nil, err
	}
	figures, err := v.insights.JobFigures(ctx, record.ID)
	if err != nil {
		return nil, err
	}
	members, err := v.mergers(ctx, record)
	if err != nil {
		return nil, err
	}
	found := &jidokav1.FoundJob{
		Job:     v.jobMessage(record, jobStateOf(record.State, anyRunning(history)), effectiveRunsOnFrom(v.current.Settings().Factory, record), members),
		Request: truncateUTF8(v.store.Request(ctx, record), maxFoundRequestSize),
		Agents:  agentRefs(agentsOf(history)),
		CostUsd: figures.Cost,
		Url:     v.engine.JobURL(record.ID),
	}
	for _, run := range history {
		if run.Route != nil && run.Route.Invalid == "" {
			found.Route = routeMessage(run.Route)
		}
	}
	return found, nil
}

func agentsOf(history []runstore.Run) []runnerv1.Agent {
	var agents []runnerv1.Agent
	for _, run := range history {
		for _, stage := range run.Stages {
			for _, agent := range stage.Agents {
				same := func(other runnerv1.Agent) bool {
					return other.Name == agent.Name && other.Harness == agent.Harness && other.Model == agent.Model && other.Effort == agent.Effort && other.Advisor == agent.Advisor
				}
				if !slices.ContainsFunc(agents, same) {
					agents = append(agents, agent)
				}
			}
		}
	}
	return agents
}
