package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// homeReadTimeout bounds asking the forge about a home repository while a runner
// waits for its run.
const homeReadTimeout = 15 * time.Second

// homeOf is the home repository of repo's project now, or empty.
func (e *Engine) homeOf(ctx context.Context, repo string) (string, error) {
	if e.Home == nil {
		return "", nil
	}
	return e.Home(ctx, repo)
}

// mayReadHome reports whether whoever a job acts for may read its project's home
// repository, whose text can end up in what the job writes.
func (e *Engine) mayReadHome(ctx context.Context, actsFor jobs.ActsFor, home, action, target string, repeats bool) error {
	return e.mayAct(ctx, access.Request{ActsFor: actsFor, Repo: home, Reads: true, Action: action, Target: target, Repeats: repeats})
}

// mayGoOn reports whether a run may go on. It may go on when whoever its job
// acts for may still write to the job's repository, and read the home
// repository the run got.
func (e *Engine) mayGoOn(ctx context.Context, job jobstore.Job, run runstore.Run) error {
	if err := e.mayShip(ctx, job); err != nil || run.Home.Repo == "" {
		return err
	}
	return e.mayReadHome(ctx, job.ActsFor, run.Home.Repo, "go on with a job", job.ID, true)
}

// homeForRun is the project's home repository as a run gets it, recorded on the
// run, or why the run must not start. It is nil for a project without one. It
// is also nil for a merge gate run, because that run reads untrusted text and
// its narrow prompt is part of its safety.
func (e *Engine) homeForRun(ctx context.Context, job jobstore.Job, run runstore.Run) (*runnerv1.ReadRepository, string) {
	if run.Head != "" {
		return nil, ""
	}
	home, err := e.homeOf(ctx, job.Repo)
	if err != nil {
		return nil, sentence(fmt.Sprintf("Jidoka could not look up the home repository of %s: %v", job.Repo, err))
	}
	if home == "" {
		return nil, ""
	}
	commit := ""
	if job.Eval {
		// A later commit could describe the change the eval job is to make. So
		// the eval job gets the one the original job had, and none when that
		// had none.
		original, err := e.Runs.FirstHome(ctx, job.ReplayOf)
		if err != nil {
			return nil, "Jidoka could not read which commit of the home repository the original job had."
		}
		if !strings.EqualFold(original.Repo, home) {
			fmt.Fprintf(e.Log, "jidoka: run %s gets no clone of %s, since the job it replays had none\n", run.ID, home)
			return nil, ""
		}
		commit = original.SHA
	}
	ctx, done := context.WithTimeout(ctx, homeReadTimeout)
	defer done()
	if err := e.mayReadHome(ctx, job.ActsFor, home, "go on with a job", job.ID, true); err != nil {
		return nil, sentence(err.Error())
	}
	read, err := e.readable(ctx, home, commit)
	if err != nil {
		return nil, sentence(fmt.Sprintf("Jidoka could not read %s, the home repository of %s: %v", home, job.Repo, err))
	}
	read.Home = true
	if err := e.Runs.SetHome(ctx, run.ID, runstore.Home{Repo: home, SHA: read.Commit}); err != nil {
		return nil, "Jidoka could not record which commit of the home repository the run gets."
	}
	return &read, ""
}

// readable is how a run reads repo at commit, or at the tip of its default
// branch when commit is empty. It holds its forge, and a token that reads it
// and nothing else where the forge can narrow one. The control plane picks the
// commit, so nothing in a run can choose what is read, or change what is
// recorded.
func (e *Engine) readable(ctx context.Context, repo, commit string) (runnerv1.ReadRepository, error) {
	forges := e.forges()
	if forges == nil {
		return runnerv1.ReadRepository{}, forge.ErrNoForge
	}
	host, ref, err := forges.Resolve(repo)
	if err != nil {
		return runnerv1.ReadRepository{}, err
	}
	if commit == "" {
		found, err := host.Access(ctx, ref)
		if err != nil {
			return runnerv1.ReadRepository{}, err
		}
		if commit, _, err = host.Blobs(ctx, ref, found.DefaultBranch, nil); err != nil {
			return runnerv1.ReadRepository{}, err
		}
	}
	token, err := host.StepToken(ctx, ref, forge.ScopeReadCode)
	if err != nil && !errors.Is(err, forge.ErrNoStepToken) {
		return runnerv1.ReadRepository{}, err
	}
	endpoint := host.Endpoint()
	return runnerv1.ReadRepository{Repository: ref.String(), Commit: commit, ForgeKind: endpoint.Kind, ForgeAPIURL: endpoint.APIURL, Token: token}, nil
}

// freshHomeTokens are new tokens for the repositories a run may read. A run goes
// on with the token it has when there is no new one: it has usually read the
// repository by then. A project whose home repository was changed or taken away
// gets no more tokens for the one the run started with.
func (e *Engine) freshHomeTokens(ctx context.Context, forges forge.Forges, job jobstore.Job, run runstore.Run) map[string]string {
	if run.Home.Repo == "" {
		return nil
	}
	failed := func(err error) map[string]string {
		fmt.Fprintf(e.Log, "jidoka: run %s gets no new token for %s: %v\n", run.ID, run.Home.Repo, err)
		return nil
	}
	home, err := e.homeOf(ctx, job.Repo)
	if err != nil {
		return failed(err)
	}
	if !strings.EqualFold(home, run.Home.Repo) {
		return failed(errors.New("it is no longer the project's home repository"))
	}
	host, ref, err := forges.Resolve(run.Home.Repo)
	if err != nil {
		return failed(err)
	}
	token, err := host.StepToken(ctx, ref, forge.ScopeReadCode)
	if errors.Is(err, forge.ErrNoStepToken) {
		return nil
	}
	if err != nil {
		return failed(err)
	}
	return map[string]string{ref.String(): token}
}
