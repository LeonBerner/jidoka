package controlplane

import (
	"testing"
	"time"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func (f *fixture) linkedJob(t *testing.T, parent, repo, title string, later jobstore.Later) jobstore.Job {
	t.Helper()
	return f.linkedJobWithKey(t, parent, repo, title, "trigger:run_1:start-work:"+title, later)
}

func (f *fixture) linkedJobWithKey(t *testing.T, parent, repo, title, key string, later jobstore.Later) jobstore.Job {
	t.Helper()
	job, created, err := f.store.CreateJob(t.Context(), jobstore.NewJob{
		Source: "trigger", Origin: jobstore.OriginTrigger, Repo: repo, Title: title, Body: "Do it", Agent: "default",
		CreatedBy: "alice", ParentJobID: parent, SourceKey: key, Later: later,
	})
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	return job
}

func (f *fixture) endAs(t *testing.T, jobID string, end jobstest.RunEnd) {
	t.Helper()
	if _, _, err := f.store.Apply(t.Context(), jobID, end.Ended()); err != nil {
		t.Fatal(err)
	}
}

func TestAJobListsItsLinkedJobsAsOnePieceOfWork(t *testing.T) {
	f := newFixture(t)
	fake := forgetest.New()
	fake.SetPull("acme/storefront", &forgetest.Pull{PR: forge.PullRequest{Number: 31}, Checks: []forge.Check{{Name: "test", State: forge.CheckPass}, {Name: "lint", State: forge.CheckFail}, {Name: "e2e", State: forge.CheckPending}}})
	f.server.forges = fake.Forges()
	f.connect(t)
	planner := f.mustRunWith(t, "plan", "default", "owner/repo", "Add a currency field everywhere", nil)
	merged := time.Now()

	api := f.linkedJob(t, planner.Id, "acme/payments-api", "Return the currency", jobstore.Later{
		OnMerge: []jobstore.Trigger{{Repo: "acme/storefront", Title: "Show the currency", Pipeline: "default", Prompt: "Show it"}},
	})
	cancelled := f.linkedJob(t, planner.Id, "acme/home", "Document the currency", jobstore.Later{
		OnMerge: []jobstore.Trigger{{Repo: "acme/home", Title: "Announce it", Pipeline: "default", Prompt: "Announce it"}},
	})
	storefront := f.linkedJob(t, planner.Id, "acme/storefront", "Show prices", jobstore.Later{})
	nested := f.linkedJobWithKey(t, api.ID, "acme/storefront", "Show the currency", "on_merge:"+api.ID+":later:0", jobstore.Later{})
	f.endAs(t, api.ID, jobstest.RunEnd{State: jobs.Done, PRNumber: 12, MergedAt: &merged})
	f.endAs(t, storefront.ID, jobstest.RunEnd{State: jobs.PRReady, PRNumber: 31})
	if _, err := f.store.Cancel(t.Context(), cancelled.ID, "alice"); err != nil {
		t.Fatal(err)
	}

	children := f.jobDetail(t, planner.Id).Children
	var order []string
	byID := map[string]*jidokav1.ChildJob{}
	for _, child := range children {
		order = append(order, child.Id)
		byID[child.Id] = child
	}
	want := []string{api.ID, nested.ID, cancelled.ID, storefront.ID}
	if len(order) != len(want) {
		t.Fatalf("children = %v, want %v", order, want)
	}
	for index := range want {
		if order[index] != want[index] {
			t.Fatalf("children = %v, want %v", order, want)
		}
	}
	if got := byID[api.ID]; got.Repo != "acme/payments-api" || got.ParentId != planner.Id || got.PullRequest.GetNumber() != 12 || got.PullRequest.GetState() != jidokav1.PullRequestState_PULL_REQUEST_STATE_MERGED || got.Checks != nil {
		t.Fatalf("merged child = %v", got)
	}
	if got := byID[nested.ID]; got.ParentId != api.ID || len(byID[api.ID].Later) != 0 {
		t.Fatalf("the job the API started = %v, and the API still lists %v", got, byID[api.ID].Later)
	}
	if got := byID[storefront.ID].Checks; got.GetPassed() != 1 || got.GetFailed() != 1 || got.GetPending() != 1 {
		t.Fatalf("open pull request's checks = %v", got)
	}
	later := byID[cancelled.ID].Later
	if len(later) != 1 || later[0].Repo != "acme/home" || later[0].Title != "Announce it" || later[0].When != "on_merge" || later[0].WillNotStart != "The job before it was cancelled" {
		t.Fatalf("a job after a cancelled one = %v", later)
	}
}

func TestWhyALaterJobWillNotStart(t *testing.T) {
	merged, now := time.Now(), time.Now()
	for name, test := range map[string]struct {
		child jobstore.Job
		when  string
		owes  bool
		want  string
	}{
		"waits for a merge":        {child: jobstore.Job{Job: jobs.Job{State: jobs.PRReady, PRNumber: 3, PRState: jobs.PROpen}}, when: "on_merge"},
		"waits for a pull request": {child: jobstore.Job{Job: jobs.Job{State: jobs.Working}}, when: "on_pr"},
		"starting":                 {child: jobstore.Job{Job: jobs.Job{State: jobs.Done, PRNumber: 3, MergedAt: &merged}}, when: "on_merge", owes: true},
		"refused at the merge":     {child: jobstore.Job{Job: jobs.Job{State: jobs.Done, PRNumber: 3, MergedAt: &merged}}, when: "on_merge", want: "Jidoka did not start it when the pull request merged: its repository or pipeline is no longer allowed"},
		"refused at the opening":   {child: jobstore.Job{Job: jobs.Job{State: jobs.PRReady, PRNumber: 3, PROpenedAt: &now}}, when: "on_pr", want: "Jidoka did not start it when the pull request opened: its repository or pipeline is no longer allowed"},
		"a closed pull request":    {child: jobstore.Job{Job: jobs.Job{State: jobs.Done, PRNumber: 3, PRState: jobs.PRClosed}}, when: "on_merge", want: "The pull request before it closed without merging"},
		"a failed job with no PR":  {child: jobstore.Job{Job: jobs.Job{State: jobs.Failed}}, when: "on_merge", want: "The job before it ended without a pull request"},
		"a failed job with a PR":   {child: jobstore.Job{Job: jobs.Job{State: jobs.Failed, PRNumber: 3, PRState: jobs.PROpen}}, when: "on_merge"},
		"a cancelled job":          {child: jobstore.Job{Job: jobs.Job{State: jobs.Cancelled, PRNumber: 3, PRState: jobs.PROpen}}, when: "on_merge", want: "The job before it was cancelled"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := willNotStart(test.child, test.when, test.owes); got != test.want {
				t.Fatalf("willNotStart = %q, want %q", got, test.want)
			}
		})
	}
}

func (f *fixture) twoRepos(t *testing.T) (dev string, open, secret *jidokav1.Job) {
	t.Helper()
	f.teamSessions(t)
	fake := forgetest.New()
	fake.SetPermission("owner/repo", "2", forge.PermissionRead)
	f.server.forges = fake.Forges()
	f.server.intake.Repositories = []string{"owner/repo", "owner/secret"}
	user, err := f.identity.UserByAccount(t.Context(), identity.GitHubHost, "2")
	if err != nil {
		t.Fatal(err)
	}
	if dev, err = f.identity.CreateScopedToken(t.Context(), "dev-laptop", identity.RoleOperator, identity.ScopeRun, identity.Maker{UserID: user.ID}); err != nil {
		t.Fatal(err)
	}
	start := func(repo string) *jidokav1.Job {
		request := promptJob("in " + repo)
		request.Repository, request.Work = repo, &jidokav1.CreateJobRequest_Prompt{Prompt: "Do it"}
		created, err := f.createJob(t, f.token, request)
		if err != nil {
			t.Fatal(err)
		}
		return created.Job
	}
	return dev, start("owner/repo"), start("owner/secret")
}

func TestALinkedJobThePersonMayNotReadIsLeftOut(t *testing.T) {
	f := newFixture(t)
	dev, open, _ := f.twoRepos(t)
	secret := f.linkedJob(t, open.Id, "owner/secret", "Secret part", jobstore.Later{})
	f.linkedJob(t, secret.ID, "owner/repo", "Under the secret part", jobstore.Later{})
	visible := f.linkedJob(t, open.Id, "owner/repo", "Open part", jobstore.Later{})
	detail, err := f.getJobAs(t, open.Id, dev)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Children) != 1 || detail.Children[0].Id != visible.ID {
		t.Fatalf("children = %v, want only %s", detail.Children, visible.ID)
	}
	if all := f.jobDetail(t, open.Id).Children; len(all) != 3 {
		t.Fatalf("the admin sees %d children, want 3", len(all))
	}
}

func TestAGateShowsTheJobsItWouldStart(t *testing.T) {
	f := newFixture(t)
	job := f.waitingJobWith(t, "gate-shown", map[string]string{
		"jobs.json": `[{"repo":"acme/storefront","title":"Show it","prompt":"Show the currency.","on_merge":[{"repo":"acme/home","prompt":"Document it."}]}]`,
	})
	gate := f.jobDetail(t, job).GetJob().GetGate()
	if len(gate.GetTriggers()) != 1 {
		t.Fatalf("gate = %v", gate)
	}
	shown := gate.Triggers[0]
	if shown.Step != "start-work" || shown.From != "jobs.json" || shown.Missing || len(shown.Jobs) != 1 || shown.Jobs[0].Repo != "acme/storefront" || shown.Jobs[0].Prompt != "Show the currency." || len(shown.Jobs[0].OnMerge) != 1 || shown.Jobs[0].OnMerge[0].Repo != "acme/home" {
		t.Fatalf("shown = %v", shown)
	}
	missing := f.jobDetail(t, f.waitingJobWith(t, "gate-missing", nil)).GetJob().GetGate().GetTriggers()
	if len(missing) != 1 || !missing[0].Missing || len(missing[0].Jobs) != 0 {
		t.Fatalf("a gate before the file was written shows %v", missing)
	}
}

func (f *fixture) waitingJobWith(t *testing.T, key string, files map[string]string) string {
	t.Helper()
	pipeline := factory.Pipeline{Name: "default", Steps: []runnerv1.Step{
		{Name: "plan", Run: "true"},
		{Name: "approve", Gate: &runnerv1.Gate{TimeoutMillis: 1000000, Message: "Start these jobs?"}},
		{Name: "start-work", Trigger: &runnerv1.Trigger{From: "jobs.json", Pipelines: []string{"default"}, Max: 10}},
	}}
	f.server.engine.Factory.Pipelines["default"] = pipeline
	f.server.factory.Pipelines["default"] = pipeline
	job := f.assign(t, key)
	advance(t, f.server.engine, job.ID)
	request := f.mustNextRun(t, f.token, stepsHello)
	f.mustComplete(t, f.token, request.RunID, runnerv1.Completion{
		State: string(runs.Waiting), GateStep: "approve",
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve", HeadSHA: "111", Patch: []byte("p"), ControlFiles: files},
	})
	return job.ID
}
