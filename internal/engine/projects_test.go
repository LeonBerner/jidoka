package engine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// asHome makes owner/repo the home repository of two projects of acme and one
// of tools, on a forge whose read tokens name what they read. owner/elsewhere
// names no home. It returns the forge and each list of repositories a read token
// was asked for.
func asHome(e *Engine) (*forgetest.Forge, *[][]string) {
	fake := fakeForge(e)
	asked := &[][]string{}
	fake.StepTokenFunc = func(_ context.Context, repo forge.RepoRef, _ forge.TokenScope) (string, error) {
		return "writes " + repo.String(), nil
	}
	fake.ReadTokenFunc = func(_ context.Context, repos []forge.RepoRef) (string, error) {
		names := make([]string, len(repos))
		for index, repo := range repos {
			names[index] = repo.String()
		}
		*asked = append(*asked, names)
		return "reads " + strings.Join(names, " "), nil
	}
	e.Projects = func(_ context.Context, repo string) ([]string, error) {
		if strings.EqualFold(repo, "owner/repo") {
			return []string{"acme/payments", "acme/storefront", "tools/cli"}, nil
		}
		return nil, nil
	}
	return fake, asked
}

func readNames(read []runnerv1.ReadRepository) []string {
	names := make([]string, len(read))
	for index, each := range read {
		names[index] = each.Repository
	}
	return names
}

// A run in a home repository may read the projects that name it, with one token
// for each owner, and no commit picked: a step clones the tip. A repository that
// names another home, or none, is not among them.
func TestARunInAHomeReadsItsProjectsWithOneTokenForEachOwner(t *testing.T) {
	e := newEngine(t)
	_, asked := asHome(e)
	newJob(t, e, jobstore.NewJob{})
	run := assignRun(t, e)
	acme := "reads acme/payments acme/storefront"
	want := []runnerv1.ReadRepository{
		{Repository: "acme/payments", ForgeKind: forge.KindGitHub, Token: acme},
		{Repository: "acme/storefront", ForgeKind: forge.KindGitHub, Token: acme},
		{Repository: "tools/cli", ForgeKind: forge.KindGitHub, Token: "reads tools/cli"},
	}
	if !slices.Equal(run.Read, want) || run.Unreadable != nil || run.ForgeToken != "writes owner/repo" {
		t.Fatalf("read = %+v, unreadable = %v, token = %q", run.Read, run.Unreadable, run.ForgeToken)
	}
	if len(*asked) != 2 {
		t.Fatalf("read tokens were asked for %v, want one for each owner", *asked)
	}

	fresh, err := e.RunToken(t.Context(), run.RunID)
	if err != nil || fresh.Token != "writes owner/repo" || fresh.Read["acme/payments"] != acme || fresh.Read["acme/storefront"] != acme || fresh.Read["tools/cli"] != "reads tools/cli" {
		t.Fatalf("fresh = %+v, err = %v", fresh, err)
	}
	if len(*asked) != 4 {
		t.Fatalf("read tokens were asked for %v, want one more for each owner", *asked)
	}

	// A project taken from the home gets no more tokens.
	e.Projects = func(context.Context, string) ([]string, error) { return []string{"tools/cli"}, nil }
	if fresh, err = e.RunToken(t.Context(), run.RunID); err != nil || len(fresh.Read) != 1 || fresh.Read["tools/cli"] == "" {
		t.Fatalf("fresh = %+v, err = %v; want a token for tools/cli alone", fresh, err)
	}
}

// Whoever the job acts for must be able to read a project on the forge. The ones
// they cannot read are left out and named, so the agent can say what it could not
// see, and no token is made for them, at the start or later.
func TestAPersonWhoReadsOneProjectGetsOnlyThatOne(t *testing.T) {
	e := newEngine(t)
	_, asked := asHome(e)
	may, _ := guarded(t, e)
	may.reads = []string{"acme/storefront"}
	run := assignRun(t, e)
	if names := readNames(run.Read); !slices.Equal(names, []string{"acme/storefront"}) || run.Read[0].Token != "reads acme/storefront" {
		t.Fatalf("read = %+v, want acme/storefront alone", run.Read)
	}
	if !slices.Equal(run.Unreadable, []string{"acme/payments", "tools/cli"}) {
		t.Fatalf("unreadable = %v", run.Unreadable)
	}
	fresh, err := e.RunToken(t.Context(), run.RunID)
	if err != nil || len(fresh.Read) != 1 || fresh.Read["acme/storefront"] == "" {
		t.Fatalf("fresh = %+v, err = %v", fresh, err)
	}
	if want := [][]string{{"acme/storefront"}, {"acme/storefront"}}; !slices.EqualFunc(*asked, want, slices.Equal[[]string]) {
		t.Fatalf("read tokens were asked for %v, want %v", *asked, want)
	}

	// Someone who reads none of them still runs the job in the home.
	e = newEngine(t)
	asHome(e)
	may, _ = guarded(t, e)
	may.reads = []string{}
	if run := assignRun(t, e); run.Read != nil || len(run.Unreadable) != 3 {
		t.Fatalf("read = %+v, unreadable = %v", run.Read, run.Unreadable)
	}
}

// When an owner's token cannot be had, each of its projects is asked for alone,
// so one the GitHub App is not installed on is left out and the others are read.
func TestAProjectJidokaGetsNoTokenForIsLeftOutAlone(t *testing.T) {
	e := newEngine(t)
	fake, _ := asHome(e)
	fake.ReadTokenFunc = func(_ context.Context, repos []forge.RepoRef) (string, error) {
		for _, repo := range repos {
			if repo.Name == "payments" {
				return "", errors.New("the GitHub App is not installed on acme/payments")
			}
		}
		return "reads " + repos[0].String(), nil
	}
	newJob(t, e, jobstore.NewJob{})
	run := assignRun(t, e)
	if names := readNames(run.Read); !slices.Equal(names, []string{"acme/storefront", "tools/cli"}) || run.Read[0].Token != "reads acme/storefront" {
		t.Fatalf("read = %+v", run.Read)
	}
	if !slices.Equal(run.Unreadable, []string{"acme/payments"}) {
		t.Fatalf("unreadable = %v", run.Unreadable)
	}
}

// Without a GitHub App, the runner's own GH_TOKEN reads the projects.
func TestAForgeWithNoStepTokensLeavesTheProjectsToTheRunnersToken(t *testing.T) {
	e := newEngine(t)
	fake, _ := asHome(e)
	fake.StepTokenFunc, fake.ReadTokenFunc = nil, nil
	newJob(t, e, jobstore.NewJob{})
	run := assignRun(t, e)
	if len(run.Read) != 3 || run.Unreadable != nil || slices.ContainsFunc(run.Read, func(each runnerv1.ReadRepository) bool { return each.Token != "" }) {
		t.Fatalf("read = %+v, unreadable = %v", run.Read, run.Unreadable)
	}
}

// An ordinary job in a project reads its home and neither the home's other
// projects nor any sibling: only a linked job of work planned in the home does.
func TestAnOrdinaryJobInAProjectReadsNoOtherProject(t *testing.T) {
	e := newEngine(t)
	asHome(e)
	newJob(t, e, jobstore.NewJob{Repo: "acme/storefront"})
	if run := assignRun(t, e); run.Read != nil || run.Unreadable != nil || run.Siblings != nil {
		t.Fatalf("read = %+v, unreadable = %v, siblings = %+v", run.Read, run.Unreadable, run.Siblings)
	}
}

// An eval job reads no project: they have gone on since the job it replays, and
// may hold the change that job planned. Neither does a merge gate run.
func TestAnEvalJobAndAMergeGateRunReadNoProjects(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(candidatePipeline, "rules")))
	fake, _ := asHome(e)
	original := newJob(t, e, jobstore.NewJob{})
	first := assignRun(t, e)
	if len(first.Read) != 3 {
		t.Fatalf("the original job reads %+v", first.Read)
	}
	complete(t, e, first.RunID, succeed(runnerv1.OutcomeNoChange, "Done."))
	candidate, err := e.Candidate(sourcesWith(candidatePipeline, "rules"))
	if err != nil {
		t.Fatal(err)
	}
	replay := newJob(t, e, jobstore.NewJob{Source: jobstore.OriginEval, SourceKey: "eval:projects", Snapshot: candidate.Snapshot, BaseSHA: evalBase, ReplayOf: original.ID, Trial: 1})
	fake.SetPR("owner/repo", replay.Branch(), &forge.PR{Number: 42})
	fake.SetPull("owner/repo", &forgetest.Pull{PR: forge.PullRequest{Number: 42, State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"}})
	run := assignRun(t, e)
	if run.Read != nil || run.Unreadable != nil {
		t.Fatalf("the eval job reads %+v", run.Read)
	}
	if fresh, err := e.RunToken(t.Context(), run.RunID); err != nil || fresh.Read != nil {
		t.Fatalf("fresh = %+v, err = %v", fresh, err)
	}
	opened(t, e, run)
	if gate := assignRun(t, e); gate.HeadSHA != "sha1" || gate.Read != nil {
		t.Fatalf("the merge gate run at %q reads %+v", gate.HeadSHA, gate.Read)
	}
}

// Only a linked job of work a job in a home planned reads the home's other
// projects and knows its siblings. A merge gate run, an eval job, an ordinary job
// and a linked job of work planned outside a home get none of it.
func TestOnlyALinkedJobOfWorkInAHomeReadsItsSiblings(t *testing.T) {
	e := newEngine(t)
	asHome(e)
	ctx := t.Context()
	planner := newJob(t, e, jobstore.NewJob{Title: "Plan"})
	child := newJob(t, e, jobstore.NewJob{Repo: "acme/storefront", ParentJobID: planner.ID, Title: "Show the currency"})
	sibling := newJob(t, e, jobstore.NewJob{Repo: "acme/payments", ParentJobID: planner.ID, Title: "Return the currency"})
	later := newJob(t, e, jobstore.NewJob{Repo: "tools/cli", ParentJobID: sibling.ID, Title: "Print the currency"})
	run := runstore.Run{ID: "run_0123456789abcdef01234567"}

	reach, err := e.projectsForRun(ctx, child, run)
	if err != nil || reach.planner == nil || reach.planner.ID != planner.ID || !slices.Equal(readNames(reach.read), []string{"acme/payments", "tools/cli"}) {
		t.Fatalf("reach = %+v, %v; want the home's other projects and the planner", reach, err)
	}
	siblings, err := e.siblingsForRun(ctx, child, reach.planner, reach.read)
	if err != nil || len(siblings) != 2 || siblings[0].JobID != sibling.ID || siblings[1].JobID != later.ID {
		t.Fatalf("siblings = %+v, %v; want the payments job and the job it started", siblings, err)
	}
	if siblings[0].Repository != "acme/payments" || siblings[0].Title != "Return the currency" || siblings[0].Branch != "" {
		t.Fatalf("sibling = %+v; want no branch before a pull request", siblings[0])
	}

	// A sibling in a repository the run may not read is left out.
	if siblings, err := e.siblingsForRun(ctx, child, reach.planner, reach.read[:1]); err != nil || len(siblings) != 1 || siblings[0].JobID != sibling.ID {
		t.Fatalf("siblings = %+v, %v; want only the one in acme/payments", siblings, err)
	}

	gate := run
	gate.Head = strings.Repeat("a", 40)
	eval := child
	eval.Eval = true
	ordinary := newJob(t, e, jobstore.NewJob{Repo: "acme/storefront", Title: "Alone"})
	outside := newJob(t, e, jobstore.NewJob{Repo: "owner/elsewhere", Title: "Plan elsewhere"})
	elsewhere := newJob(t, e, jobstore.NewJob{Repo: "acme/storefront", ParentJobID: outside.ID, Title: "Linked elsewhere"})
	for name, each := range map[string]struct {
		job jobstore.Job
		run runstore.Run
	}{
		"a merge gate run": {child, gate},
		"an eval job":      {eval, run},
		"an ordinary job":  {ordinary, run},
		"a linked job of work planned outside a home": {elsewhere, run},
	} {
		reach, err := e.projectsForRun(ctx, each.job, each.run)
		if err != nil || reach.read != nil || reach.unreadable != nil || reach.planner != nil {
			t.Errorf("%s reads %+v, %v; want nothing", name, reach, err)
		}
	}
}
