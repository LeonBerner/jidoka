package engine

import (
	"context"
	"errors"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

var homeCommit, laterHome = strings.Repeat("a", 40), strings.Repeat("b", 40)

// withHome gives owner/repo the home repository owner/home, at homeCommit on a
// forge whose tokens say what they are for.
func withHome(e *Engine) *forgetest.Forge {
	fake := fakeForge(e)
	onMain(fake, "owner/home", homeCommit, nil)
	fake.StepTokenFunc = func(_ context.Context, repo forge.RepoRef, scope forge.TokenScope) (string, error) {
		if scope == forge.ScopeReadCode {
			return "reads " + repo.String(), nil
		}
		return "writes " + repo.String(), nil
	}
	e.Home = func(_ context.Context, repo string) (string, error) {
		if strings.EqualFold(repo, "owner/repo") {
			return "owner/home", nil
		}
		return "", nil
	}
	return fake
}

func homeOfRun(t *testing.T, e *Engine, runID string) runstore.Home {
	t.Helper()
	run, err := e.Runs.Get(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return run.Home
}

func TestARunGetsItsProjectsHomeAtOneCommitWithATokenThatReadsItAlone(t *testing.T) {
	e := newEngine(t)
	withHome(e)
	may, job := guarded(t, e)
	run := assignRun(t, e)
	want := runnerv1.ReadRepository{Repository: "owner/home", Commit: homeCommit, Home: true, ForgeKind: forge.KindGitHub, Token: "reads owner/home"}
	if len(run.Read) != 1 || run.Read[0] != want || run.ForgeToken != "writes owner/repo" {
		t.Fatalf("read = %+v, token = %q; want %+v and the job's own token", run.Read, run.ForgeToken, want)
	}
	if got := homeOfRun(t, e, run.RunID); got != (runstore.Home{Repo: "owner/home", SHA: homeCommit}) {
		t.Fatalf("the run records %+v", got)
	}
	asked := false
	for _, request := range may.asked {
		asked = asked || request.Repo == "owner/home" && request.Reads && request.ActsFor == alice && request.Target == job.ID
	}
	if !asked {
		t.Fatalf("asked %+v, want whether alice may read the home", may.asked)
	}

	e2 := newEngine(t)
	if run := assignOn(t, e2, "owner/other", "none", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}}); run.Read != nil {
		t.Fatalf("a project with no home reads %+v", run.Read)
	}
}

// refusesHome lets people write to every repository and not read owner/home.
type refusesHome struct {
	fakeAccess
	refusal *access.Refusal
}

func (r *refusesHome) Check(_ context.Context, request access.Request) error {
	if request.Repo == "owner/home" {
		return r.refusal
	}
	return nil
}

// Text from the home can end up in what a job writes. So a job for someone who
// may not read it does not start. A run stops when they may no longer read it.
func TestNobodyGetsAHomeTheyMayNotRead(t *testing.T) {
	refusal := &access.Refusal{Request: access.Request{Action: "go on with a job", Repo: "owner/home", Reads: true}, Reason: "alice has no access to it"}
	e := newEngine(t)
	withHome(e)
	job := newJob(t, e, jobstore.NewJob{ActsFor: alice})
	queueRuns(t, e)
	may := &refusesHome{refusal: refusal}
	e.Access = may
	if run := assign(t, e); run != nil {
		t.Fatalf("a runner was given %+v", run)
	}
	if got, said := state(t, e, job.ID), lastMessage(t, e, job.ID); got != jobs.Failed || !strings.Contains(said, "owner/home") || !strings.Contains(said, refusal.Reason) {
		t.Fatalf("job = %s and says %q, want failed with the home and why", got, said)
	}

	e = newEngine(t)
	withHome(e)
	_, job = guarded(t, e)
	run := assignRun(t, e)
	e.Access = may
	if _, err := e.RunToken(t.Context(), run.RunID); !errors.Is(err, refusal) {
		t.Fatalf("err = %v, want the refusal", err)
	}
	if got := state(t, e, job.ID); got != jobs.Failed {
		t.Fatalf("job = %s, want failed", got)
	}
}

func TestARunWhoseHomeCannotBeReadDoesNotStart(t *testing.T) {
	e := newEngine(t)
	fake := withHome(e)
	fake.StepTokenFunc = func(_ context.Context, repo forge.RepoRef, scope forge.TokenScope) (string, error) {
		if scope == forge.ScopeReadCode {
			return "", errors.New("the GitHub App is not installed on it")
		}
		return "token", nil
	}
	job := newJob(t, e, jobstore.NewJob{})
	queueRuns(t, e)
	if run := assign(t, e); run != nil {
		t.Fatalf("a runner was given %+v", run)
	}
	if said := lastMessage(t, e, job.ID); !strings.Contains(said, "owner/home") || !strings.Contains(said, "not installed") {
		t.Fatalf("the job says %q, want the home and why", said)
	}
}

// Without a GitHub App, the runner's own GH_TOKEN reads the home.
func TestAForgeWithNoStepTokensLeavesTheHomeToTheRunnersToken(t *testing.T) {
	e := newEngine(t)
	withHome(e).StepTokenFunc = nil
	newJob(t, e, jobstore.NewJob{})
	if run := assignRun(t, e); len(run.Read) != 1 || run.Read[0].Token != "" || run.Read[0].Commit != homeCommit {
		t.Fatalf("read = %+v", run.Read)
	}
}

func TestAStepsFreshTokensIncludeTheHomes(t *testing.T) {
	e := newEngine(t)
	fake := withHome(e)
	newJob(t, e, jobstore.NewJob{})
	run := assignRun(t, e)
	fresh, err := e.RunToken(t.Context(), run.RunID)
	if err != nil || fresh.Token != "writes owner/repo" || fresh.Read["owner/home"] != "reads owner/home" {
		t.Fatalf("fresh = %+v, err = %v", fresh, err)
	}

	// The run keeps the token it has when there is no new one.
	tokens := fake.StepTokenFunc
	fake.StepTokenFunc = func(ctx context.Context, repo forge.RepoRef, scope forge.TokenScope) (string, error) {
		if scope == forge.ScopeReadCode {
			return "", errors.New("no answer")
		}
		return tokens(ctx, repo, scope)
	}
	if fresh, err = e.RunToken(t.Context(), run.RunID); err != nil || fresh.Token == "" || len(fresh.Read) != 0 {
		t.Fatalf("fresh = %+v, err = %v; want the job's token alone", fresh, err)
	}

	// A home the project no longer has gets no more tokens.
	fake.StepTokenFunc = tokens
	e.Home = func(context.Context, string) (string, error) { return "owner/elsewhere", nil }
	if fresh, err = e.RunToken(t.Context(), run.RunID); err != nil || len(fresh.Read) != 0 {
		t.Fatalf("fresh = %+v, err = %v; want no token for a home that was taken away", fresh, err)
	}
}

// An eval job reads the home as the job it replays did, and nothing when that
// job had none. A later commit could describe the change it is to make. Neither
// job's merge gate run gets the home.
func TestAnEvalJobReadsTheCommitItsOriginalReadAndAMergeGateRunNone(t *testing.T) {
	for _, had := range []bool{true, false} {
		e := newSnapshotEngine(t, loadSources(t, sourcesWith(candidatePipeline, "rules")))
		fake := withHome(e)
		home := e.Home
		if !had {
			e.Home = nil
		}
		original := newJob(t, e, jobstore.NewJob{})
		complete(t, e, assignRun(t, e).RunID, succeed(runnerv1.OutcomeNoChange, "Done."))
		e.Home = home
		onMain(fake, "owner/home", laterHome, nil)

		candidate, err := e.Candidate(sourcesWith(candidatePipeline, "rules"))
		if err != nil {
			t.Fatal(err)
		}
		replay := newJob(t, e, jobstore.NewJob{Source: jobstore.OriginEval, SourceKey: "eval:home", Snapshot: candidate.Snapshot, BaseSHA: evalBase, ReplayOf: original.ID, Trial: 1})
		fake.SetPR("owner/repo", replay.Branch(), &forge.PR{Number: 42})
		fake.SetPull("owner/repo", &forgetest.Pull{PR: forge.PullRequest{Number: 42, State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"}})
		run := assignRun(t, e)
		if had && (len(run.Read) != 1 || run.Read[0].Commit != homeCommit) {
			t.Fatalf("the eval job reads %+v, want %s", run.Read, homeCommit)
		}
		if !had && run.Read != nil {
			t.Fatalf("the eval job reads %+v, though its original read nothing", run.Read)
		}
		opened(t, e, run)
		gate := assignRun(t, e)
		if gate.HeadSHA != "sha1" || gate.Read != nil || homeOfRun(t, e, gate.RunID) != (runstore.Home{}) {
			t.Fatalf("the merge gate run at %q reads %+v", gate.HeadSHA, gate.Read)
		}
	}
}
