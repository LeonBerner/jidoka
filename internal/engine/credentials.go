package engine

import (
	"context"
	"errors"
	"fmt"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// runAccess is how a run reaches its repository's forge: the token, the git
// identity it commits as, and the forge's endpoint.
type runAccess struct {
	token    string
	identity forge.Identity
	endpoint forge.Endpoint
}

// runCredentials is how a run of repo reaches its forge, or why the run must
// fail. Without a forge token, the runner uses its own; without a forge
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
	token, err := host.StepToken(ctx, ref)
	switch {
	case errors.Is(err, forge.ErrNoStepToken):
	case err != nil:
		return runAccess{}, sentence(fmt.Sprintf("Jidoka could not get a token for %s: %v", ref.Host, err))
	default:
		access.token = token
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

// ErrNoGitHubApp means the control plane has no GitHub App to make tokens with.
var ErrNoGitHubApp = errors.New("the control plane has no GitHub App, so runs use the runner's GH_TOKEN")

// RunToken makes a new token for an active run's repository, and nothing
// else, so a run can last longer than one token. It first checks that whoever
// the job acts for may still write, and ends the run when they may not: the
// runner asks before each step, so before each that pushes or merges.
func (e *Engine) RunToken(ctx context.Context, runID string) (string, error) {
	run, err := e.Runs.Get(ctx, runID)
	if err != nil {
		return "", err
	}
	if run.Status != runs.Running {
		return "", runstore.ErrNotActive
	}
	job, err := e.Store.Job(ctx, run.JobID)
	if err != nil {
		return "", err
	}
	if err := e.mayShip(ctx, job); err != nil {
		if access.Permanent(err) {
			return "", errors.Join(err, e.refuse(ctx, runID, sentence(err.Error())))
		}
		return "", err
	}
	forges := e.forges()
	if forges == nil {
		return "", ErrNoGitHubApp
	}
	host, ref, err := forges.Resolve(job.Repo)
	if err != nil {
		return "", err
	}
	token, err := host.StepToken(ctx, ref)
	if errors.Is(err, forge.ErrNoStepToken) {
		return "", ErrNoGitHubApp
	}
	return token, err
}

// Heartbeat renews a run's lease and reports whether the runner should stop it.
// A runner whose steps run where it cannot ask for a token before each has no
// other check while a run goes, so a heartbeat also ends a run whose job acts
// for someone who may no longer write.
func (e *Engine) Heartbeat(ctx context.Context, runID string) (bool, error) {
	stop, err := e.Store.RenewLease(ctx, runID, e.now().Add(LeaseDuration))
	if err != nil || stop {
		return stop, err
	}
	return e.stopIfRefused(ctx, runID)
}
