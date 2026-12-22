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

const homeReadTimeout = 15 * time.Second

func (e *Engine) homeOf(ctx context.Context, repo string) (string, error) {
	if e.Home == nil {
		return "", nil
	}
	return e.Home(ctx, repo)
}

func (e *Engine) mayReadHome(ctx context.Context, actsFor jobs.ActsFor, home, action, target string, repeats bool) error {
	return e.mayAct(ctx, access.Request{ActsFor: actsFor, Repo: home, Reads: true, Action: action, Target: target, Repeats: repeats})
}

func (e *Engine) mayGoOn(ctx context.Context, job jobstore.Job, run runstore.Run) error {
	if err := e.mayShip(ctx, job); err != nil || run.Home.Repo == "" {
		return err
	}
	return e.mayReadHome(ctx, job.ActsFor, run.Home.Repo, "go on with a job", job.ID, true)
}

// homeForRun gives a merge gate run no home, because that run reads untrusted
// text and its narrow prompt is part of its safety.
func (e *Engine) homeForRun(ctx context.Context, job jobstore.Job, run runstore.Run) (*runnerv1.ReadRepository, string) {
	if run.Head != "" {
		return nil, ""
	}
	home, err := e.homeOf(ctx, job.Repo)
	if err != nil {
		return nil, jobs.Sentence(fmt.Sprintf("Jidoka could not look up the home repository of %s: %v", job.Repo, err))
	}
	if home == "" {
		return nil, ""
	}
	commit := ""
	if job.Eval {
		// A later commit could describe the change the eval job is to make.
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
		return nil, jobs.Sentence(err.Error())
	}
	read, err := e.readable(ctx, home, commit)
	if err != nil {
		return nil, jobs.Sentence(fmt.Sprintf("Jidoka could not read %s, the home repository of %s: %v", home, job.Repo, err))
	}
	read.Home = true
	if err := e.Runs.SetHome(ctx, run.ID, runstore.Home{Repo: home, SHA: read.Commit}); err != nil {
		return nil, "Jidoka could not record which commit of the home repository the run gets."
	}
	return &read, ""
}

// The control plane picks the commit, so nothing in a run can choose what is
// read, or change what is recorded.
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

// A run goes on with the token it has when freshHomeTokens has no new one: it
// has usually read the repository by then.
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
