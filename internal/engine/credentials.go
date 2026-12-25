package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

type runAccess struct {
	token    string
	agent    string
	identity forge.Identity
	endpoint forge.Endpoint
}

func runCredentials(ctx context.Context, cfg *runConfig, forges forge.Forges, repo string) (runAccess, string) {
	access := runAccess{identity: forge.Identity{Name: cfg.handle, Email: BotEmail(cfg.handle)}}
	if forges == nil {
		return access, ""
	}
	host, ref, err := forges.Resolve(repo)
	if err != nil {
		return runAccess{}, jobs.Sentence(fmt.Sprintf("Jidoka cannot reach the repository: %v", err))
	}
	access.endpoint = host.Endpoint()
	token, err := host.StepToken(ctx, ref, forge.ScopeJob)
	switch {
	case errors.Is(err, forge.ErrNoStepToken):
	case err != nil:
		return runAccess{}, jobs.Sentence(fmt.Sprintf("Jidoka could not get a token for %s: %v", ref.Host, err))
	default:
		access.token = token
	}
	if access.agent, err = agentToken(ctx, host, ref); err != nil {
		return runAccess{}, jobs.Sentence(fmt.Sprintf("Jidoka could not get a token for %s that only reads: %v", ref.Host, err))
	}
	found, err := host.Identity(ctx)
	switch {
	case errors.Is(err, forge.ErrNoIdentity):
	case err != nil:
		return runAccess{}, jobs.Sentence(fmt.Sprintf("Jidoka could not look up its bot account on %s: %v", ref.Host, err))
	default:
		access.identity = found
	}
	return access, ""
}

func agentToken(ctx context.Context, host forge.Forge, repo forge.RepoRef) (string, error) {
	token, err := host.StepToken(ctx, repo, forge.ScopeRead)
	if errors.Is(err, forge.ErrNoStepToken) {
		return "", nil
	}
	return token, err
}

var ErrNoGitHubApp = errors.New("the control plane has no GitHub App, so runs use the runner's GH_TOKEN")

// RunToken ends the run when whoever the job acts for may no longer write, or
// read what the run reads. The runner asks before each step.
func (e *Engine) RunToken(ctx context.Context, runID string) (runnerv1.RefreshedToken, error) {
	run, err := e.Store.Run(ctx, runID)
	if err != nil {
		return runnerv1.RefreshedToken{}, err
	}
	if run.Status != runs.Running {
		return runnerv1.RefreshedToken{}, jobstore.ErrNotActive
	}
	job, err := e.Store.Job(ctx, run.JobID)
	if err != nil {
		return runnerv1.RefreshedToken{}, err
	}
	if err := e.mayGoOn(ctx, job, run); err != nil {
		if access.Permanent(err) {
			return runnerv1.RefreshedToken{}, errors.Join(err, e.refuse(ctx, runID, jobs.Sentence(err.Error())))
		}
		return runnerv1.RefreshedToken{}, err
	}
	forges := e.forges()
	if forges == nil {
		return runnerv1.RefreshedToken{}, ErrNoGitHubApp
	}
	host, ref, err := forges.Resolve(job.Repo)
	if err != nil {
		return runnerv1.RefreshedToken{}, err
	}
	token, err := host.StepToken(ctx, ref, forge.ScopeJob)
	if errors.Is(err, forge.ErrNoStepToken) {
		return runnerv1.RefreshedToken{}, ErrNoGitHubApp
	}
	if err != nil {
		return runnerv1.RefreshedToken{}, err
	}
	agent, err := agentToken(ctx, host, ref)
	if err != nil {
		return runnerv1.RefreshedToken{}, err
	}
	read := map[string]string{}
	maps.Copy(read, e.freshProjectTokens(ctx, job, run))
	maps.Copy(read, e.freshHomeTokens(ctx, forges, job, run))
	if len(read) == 0 {
		read = nil
	}
	return runnerv1.RefreshedToken{Token: token, Agent: agent, Read: read}, nil
}

// Some runners cannot ask for a token before each step. So Heartbeat also ends
// a run whose job acts for someone who may no longer write.
func (e *Engine) Heartbeat(ctx context.Context, runID string) (bool, error) {
	stop, err := e.Store.RenewLease(ctx, runID, e.now().Add(LeaseDuration))
	if err != nil || stop {
		return stop, err
	}
	return e.stopIfRefused(ctx, runID)
}
