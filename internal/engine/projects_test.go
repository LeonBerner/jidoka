package engine_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func asHome(e *engine.Engine) (*forgetest.Forge, *[][]string) {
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
	onMain(fake, "owner/repo", homeCommit, nil)
	setHome(e, "owner/repo", "acme/payments", "acme/storefront", "tools/cli")
	return fake, asked
}

func readNames(read []runnerv1.ReadRepository) []string {
	names := make([]string, len(read))
	for index, each := range read {
		names[index] = each.Repository
	}
	return names
}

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

	setHome(e, "", "acme/payments", "acme/storefront")
	if fresh, err = e.RunToken(t.Context(), run.RunID); err != nil || len(fresh.Read) != 1 || fresh.Read["tools/cli"] == "" {
		t.Fatalf("fresh = %+v, err = %v; want a token for tools/cli alone", fresh, err)
	}
}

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

	e = newEngine(t)
	asHome(e)
	may, _ = guarded(t, e)
	may.reads = []string{}
	if run := assignRun(t, e); run.Read != nil || len(run.Unreadable) != 3 {
		t.Fatalf("read = %+v, unreadable = %v", run.Read, run.Unreadable)
	}
}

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

func TestAnOrdinaryJobInAProjectReadsNoOtherProject(t *testing.T) {
	e := newEngine(t)
	asHome(e)
	newJob(t, e, jobstore.NewJob{Repo: "acme/storefront"})
	if run := assignRun(t, e); !slices.Equal(readNames(run.Read), []string{"owner/repo"}) || run.Unreadable != nil || run.Siblings != nil {
		t.Fatalf("read = %+v, unreadable = %v, siblings = %+v, want only the home", run.Read, run.Unreadable, run.Siblings)
	}
}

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
	replay := newJob(t, e, jobstore.NewJob{Source: jobstore.OriginEval, SourceKey: "eval:projects", ParentJobID: original.ID, Snapshot: candidate.Snapshot, BaseSHA: evalBase, ReplayOf: original.ID, Trial: 1})
	fake.SetPR("owner/repo", replay.Branch(), &forge.PR{Number: 42})
	fake.SetPull("owner/repo", &forgetest.Pull{PR: forge.PullRequest{Number: 42, State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"}})
	run := assignRun(t, e)
	if run.Read != nil || run.Unreadable != nil || run.Siblings != nil {
		t.Fatalf("the eval job reads %+v with siblings %+v", run.Read, run.Siblings)
	}
	if fresh, err := e.RunToken(t.Context(), run.RunID); err != nil || fresh.Read != nil {
		t.Fatalf("fresh = %+v, err = %v", fresh, err)
	}
	opened(t, e, run)
	if gate := assignRun(t, e); gate.HeadSHA != "sha1" || gate.Read != nil {
		t.Fatalf("the merge gate run at %q reads %+v", gate.HeadSHA, gate.Read)
	}
}

func TestOnlyALinkedJobOfWorkInAHomeReadsItsSiblings(t *testing.T) {
	e := newMergingEngine(t)
	asHome(e)
	judgedPull(e)
	planner := newJob(t, e, jobstore.NewJob{Title: "Plan"})
	child := newJob(t, e, jobstore.NewJob{Repo: "acme/storefront", ParentJobID: planner.ID, Title: "Show the currency"})
	sibling := newJob(t, e, jobstore.NewJob{Repo: "acme/payments", ParentJobID: planner.ID, Title: "Return the currency"})
	later := newJob(t, e, jobstore.NewJob{Repo: "tools/cli", ParentJobID: sibling.ID, Title: "Print the currency"})
	ordinary := newJob(t, e, jobstore.NewJob{Repo: "acme/storefront", Title: "Alone"})
	outside := newJob(t, e, jobstore.NewJob{Repo: "owner/elsewhere", Title: "Plan elsewhere"})
	elsewhere := newJob(t, e, jobstore.NewJob{Repo: "acme/storefront", ParentJobID: outside.ID, Title: "Linked elsewhere"})
	sent := runsOf(t, e)

	run := sent[child.ID]
	if names := readNames(run.Read); !slices.Equal(names, []string{"owner/repo", "acme/payments", "tools/cli"}) {
		t.Fatalf("read = %v, want the home and its other projects", names)
	}
	siblings := run.Siblings
	if len(siblings) != 2 || siblings[0].JobID != sibling.ID || siblings[1].JobID != later.ID {
		t.Fatalf("siblings = %+v; want the payments job and the job it started", siblings)
	}
	if siblings[0].Repository != "acme/payments" || siblings[0].Title != "Return the currency" || siblings[0].Branch != "" {
		t.Fatalf("sibling = %+v; want no branch before a pull request", siblings[0])
	}

	fakeForge(e).SetPull("acme/storefront", &forgetest.Pull{PR: forge.PullRequest{Number: 42, State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"}})
	opened(t, e, run)
	gate := assignRun(t, e)
	if gate.JobID != child.ID || gate.HeadSHA == "" {
		t.Fatalf("run = %+v, want the merge gate run of %s", gate, child.ID)
	}
	for name, reads := range map[string]struct {
		run  *runnerv1.RunRequest
		want []string
	}{
		"a merge gate run": {gate, nil},
		"an ordinary job":  {sent[ordinary.ID], []string{"owner/repo"}},
		"a linked job of work planned outside a home": {sent[elsewhere.ID], []string{"owner/repo"}},
	} {
		run := reads.run
		if !slices.Equal(readNames(run.Read), reads.want) || run.Unreadable != nil || run.Siblings != nil {
			t.Errorf("%s reads %+v, not %v, with siblings %+v; want %v", name, run.Read, run.Unreadable, run.Siblings, reads.want)
		}
	}
}

func TestALinkedJobSeesNoSiblingInAProjectItMayNotRead(t *testing.T) {
	e := newEngine(t)
	asHome(e)
	may, planner := guarded(t, e)
	may.reads = []string{"acme/payments"}
	child := newJob(t, e, jobstore.NewJob{Repo: "acme/storefront", ParentJobID: planner.ID, ActsFor: alice, Title: "Show the currency"})
	sibling := newJob(t, e, jobstore.NewJob{Repo: "acme/payments", ParentJobID: planner.ID, ActsFor: alice, Title: "Return the currency"})
	newJob(t, e, jobstore.NewJob{Repo: "tools/cli", ParentJobID: sibling.ID, ActsFor: alice, Title: "Print the currency"})
	if run := runsOf(t, e)[child.ID]; len(run.Siblings) != 1 || run.Siblings[0].JobID != sibling.ID || !slices.Equal(run.Unreadable, []string{"tools/cli"}) {
		t.Fatalf("siblings = %+v, unreadable = %v; want only the one in acme/payments", run.Siblings, run.Unreadable)
	}
}
