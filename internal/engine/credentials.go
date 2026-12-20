package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// runAccess is how a run reaches its repository's forge. It holds these:
//   - the token
//   - the token its agents get, which only reads
//   - the git identity it commits as
//   - the forge's endpoint
type runAccess struct {
	token    string
	agent    string
	identity forge.Identity
	endpoint forge.Endpoint
}

// runCredentials is how a run of repo reaches its forge, or why the run must
// fail. Without a forge token, the runner uses its own. Without a forge
// identity, the run commits as the handle.
func runCredentials(ctx context.Context, cfg *runConfig, forges forge.Forges, repo string) (runAccess, string) {
	access := runAccess{identity: forge.Identity{Name: cfg.handle, Email: BotEmail(cfg.handle)}}
	if forges == nil {
		return access, ""
	}
	host, ref, err := forges.Resolve(repo)
	if err != nil {
		return runAccess{}, sentence(fmt.Sprintf("Jidoka cannot reach the repository: %v", err))
	}
	access.endpoint = host.Endpoint()
	token, err := host.StepToken(ctx, ref, forge.ScopeJob)
	switch {
	case errors.Is(err, forge.ErrNoStepToken):
	case err != nil:
		return runAccess{}, sentence(fmt.Sprintf("Jidoka could not get a token for %s: %v", ref.Host, err))
	default:
		access.token = token
	}
	if access.agent, err = agentToken(ctx, host, ref); err != nil {
		return runAccess{}, sentence(fmt.Sprintf("Jidoka could not get a token for %s that only reads: %v", ref.Host, err))
	}
	found, err := host.Identity(ctx)
	switch {
	case errors.Is(err, forge.ErrNoIdentity):
	case err != nil:
		return runAccess{}, sentence(fmt.Sprintf("Jidoka could not look up its bot account on %s: %v", ref.Host, err))
	default:
		access.identity = found
	}
	return access, ""
}

// agentToken is the token a run's agents get for repo, which only reads, or
// empty when the forge cannot make one.
func agentToken(ctx context.Context, host forge.Forge, repo forge.RepoRef) (string, error) {
	token, err := host.StepToken(ctx, repo, forge.ScopeRead)
	if errors.Is(err, forge.ErrNoStepToken) {
		return "", nil
	}
	return token, err
}

// ErrNoGitHubApp means the control plane has no GitHub App to make tokens with.
var ErrNoGitHubApp = errors.New("the control plane has no GitHub App, so runs use the runner's GH_TOKEN")

// RunToken makes new tokens for an active run, so a run can last longer than
// one token. It makes one for its repository, one that only reads it for its
// agents, and one for each repository it may read. First it checks that whoever
// the job acts for may still write, and read what the run reads. It ends the
// run when they may not. The runner asks before each step, so before each that
// pushes or merges.
func (e *Engine) RunToken(ctx context.Context, runID string) (runnerv1.RefreshedToken, error) {
	run, err := e.Runs.Get(ctx, runID)
	if err != nil {
		return runnerv1.RefreshedToken{}, err
	}
	if run.Status != runs.Running {
		return runnerv1.RefreshedToken{}, runstore.ErrNotActive
	}
	job, err := e.Store.Job(ctx, run.JobID)
	if err != nil {
		return runnerv1.RefreshedToken{}, err
	}
	if err := e.mayGoOn(ctx, job, run); err != nil {
		if access.Permanent(err) {
			return runnerv1.RefreshedToken{}, errors.Join(err, e.refuse(ctx, runID, sentence(err.Error())))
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

// Heartbeat renews a run's lease and reports whether the runner should stop it.
// Some runners run steps where they cannot ask for a token before each. Such a
// runner has no other check while a run goes. So a heartbeat also ends a run
// whose job acts for someone who may no longer write.
func (e *Engine) Heartbeat(ctx context.Context, runID string) (bool, error) {
	stop, err := e.Store.RenewLease(ctx, runID, e.now().Add(LeaseDuration))
	if err != nil || stop {
		return stop, err
	}
	return e.stopIfRefused(ctx, runID)
}
