package controlplane_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func planning() *factory.Factory {
	return planetest.Pipelines(
		factory.Pipeline{Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "true"}}},
		factory.Pipeline{Name: "plan", Steps: []runnerv1.Step{
			{Name: "plan", Run: "true"},
			{Name: "start-work", Trigger: &runnerv1.Trigger{From: "jobs.json", Pipelines: []string{"default"}, Max: 10}},
		}},
		factory.Pipeline{Name: "approved", Steps: []runnerv1.Step{
			{Name: "plan", Run: "true"},
			{Name: "approve", Gate: &runnerv1.Gate{TimeoutMillis: 1000000, Message: "Start these jobs?"}},
			{Name: "start-work", Trigger: &runnerv1.Trigger{From: "jobs.json", Pipelines: []string{"default"}, Max: 10}},
		}},
	)
}

func withHome(home string, projects ...string) func(*config.Config) {
	return func(c *config.Config) {
		for _, project := range projects {
			c.GitHub.Repositories = append(c.GitHub.Repositories, project)
			c.Projects[project] = factory.ProjectSettings{Home: home}
		}
	}
}

func homeOnForge(repository string) *forgetest.Forge {
	github, commit := forgetest.New(), strings.Repeat("e", 40)
	github.SetAccess(repository, forge.Access{DefaultBranch: "main"})
	github.SetBranch(repository, "main", commit)
	github.SetCommit(repository, commit, nil)
	return github
}

func planOf(pipeline, key string) *jidokav1.CreateJobRequest {
	request := planetest.NewJob(key)
	request.Pipeline = pipeline
	return request
}

func startsLinked(jobs ...runnerv1.LinkedJob) runnerv1.Completion {
	completion := planetest.Succeeded("Planned.")
	completion.Triggers = []runnerv1.TriggerRequest{{Step: "start-work", Jobs: jobs}}
	return completion
}

func startedBy(t *testing.T, p *planetest.Plane, id string, count int) map[string]*jidokav1.ChildJob {
	t.Helper()
	byTitle := map[string]*jidokav1.ChildJob{}
	for _, child := range p.WaitForChildren(t, id, count) {
		byTitle[child.Title] = child
	}
	return byTitle
}

func TestAJobListsItsLinkedJobsAsOnePieceOfWork(t *testing.T) {
	const paymentsAPI, home, storefront = "acme/payments-api", "acme/home", "acme/storefront"
	github := homeOnForge(planetest.Repository)
	p := planetest.Start(t, planetest.Options{
		Config:  withHome(planetest.Repository, paymentsAPI, home, storefront),
		Forges:  github.Forges(),
		Factory: planning(),
	})
	runner := p.NewRunner(t, "runner-1")
	planner := p.StartJob(t, planOf("plan", "plan"))
	runner.Complete(t, runner.Next(t).RunID, startsLinked(
		runnerv1.LinkedJob{Repo: paymentsAPI, Title: "Return the currency", Prompt: "Do it", OnMerge: []runnerv1.LinkedJob{{Repo: storefront, Title: "Show the currency", Prompt: "Show it"}}},
		runnerv1.LinkedJob{Repo: home, Title: "Document the currency", Prompt: "Do it", OnMerge: []runnerv1.LinkedJob{{Repo: home, Title: "Announce it", Prompt: "Announce it"}}},
		runnerv1.LinkedJob{Repo: storefront, Title: "Show prices", Prompt: "Do it"},
	))
	started := startedBy(t, p, planner.Id, 3)
	api, cancelled, prices := started["Return the currency"].Id, started["Document the currency"].Id, started["Show prices"].Id
	planetest.Must(t, p.Operator.Jobs.CancelJob, &jidokav1.CancelJobRequest{JobId: cancelled})

	github.SetPR(paymentsAPI, "jidoka/"+api, &forge.PR{Number: 12, Merged: true, MergeSHA: strings.Repeat("a", 40), ChangedAt: time.Now()})
	github.SetPR(storefront, "jidoka/"+prices, &forge.PR{Number: 31})
	github.SetPull(storefront, &forgetest.Pull{PR: forge.PullRequest{Number: 31, State: forge.PROpen}, Checks: []forge.Check{{Name: "test", State: forge.CheckPass}, {Name: "lint", State: forge.CheckFail}, {Name: "e2e", State: forge.CheckPending}}})
	for _, run := range []*runnerv1.RunRequest{runner.Next(t), runner.Next(t)} {
		if run.JobID != api && run.JobID != prices {
			t.Fatalf("run = %+v, want one of %s and %s", run, api, prices)
		}
		runner.Complete(t, run.RunID, planetest.Succeeded("Opened a pull request."))
	}
	p.WaitForState(t, api, jidokav1.JobState_JOB_STATE_DONE)
	p.WaitForState(t, prices, jidokav1.JobState_JOB_STATE_PR_READY)
	nested := p.WaitForChildren(t, planner.Id, 4)[1].Id

	var order []string
	byID := map[string]*jidokav1.ChildJob{}
	for _, child := range p.Job(t, planner.Id).Children {
		order = append(order, child.Id)
		byID[child.Id] = child
	}
	if want := []string{api, nested, cancelled, prices}; !slices.Equal(order, want) {
		t.Fatalf("children = %v, want %v", order, want)
	}
	if got := byID[api]; got.Repo != paymentsAPI || got.ParentId != planner.Id || got.PullRequest.GetNumber() != 12 || got.PullRequest.GetState() != jidokav1.PullRequestState_PULL_REQUEST_STATE_MERGED || got.Checks != nil {
		t.Fatalf("merged child = %v", got)
	}
	if got := byID[nested]; got.Title != "Show the currency" || got.ParentId != api || len(byID[api].Later) != 0 {
		t.Fatalf("the job the API started = %v, and the API still lists %v", got, byID[api].Later)
	}
	if got := byID[prices].Checks; got.GetPassed() != 1 || got.GetFailed() != 1 || got.GetPending() != 1 {
		t.Fatalf("open pull request's checks = %v", got)
	}
	later := byID[cancelled].Later
	if len(later) != 1 || later[0].Repo != home || later[0].Title != "Announce it" || later[0].When != "on_merge" || later[0].WillNotStart != "The job before it was cancelled" {
		t.Fatalf("a job after a cancelled one = %v", later)
	}
}

func TestALinkedJobThePersonMayNotReadIsLeftOut(t *testing.T) {
	github := homeOnForge(planetest.Repository)
	github.SetPermission(planetest.Repository, "2", forge.PermissionRead)
	p := planetest.Start(t, planetest.Options{
		Config:  withHome(planetest.Repository, secretRepo),
		Forges:  github.Forges(),
		Factory: planning(),
	})
	dev := p.TokenOf(t, p.NewTeam(t).Member, identity.ScopeRun)
	runner := p.NewRunner(t, "runner-1")
	parent := p.StartJob(t, planOf("plan", "plan"))
	runner.Complete(t, runner.Next(t).RunID, startsLinked(
		runnerv1.LinkedJob{Repo: secretRepo, Title: "Secret part", Prompt: "Do it", OnMerge: []runnerv1.LinkedJob{{Repo: planetest.Repository, Title: "Under the secret part", Prompt: "Do it"}}},
		runnerv1.LinkedJob{Repo: planetest.Repository, Title: "Open part", Prompt: "Do it"},
	))
	started := startedBy(t, p, parent.Id, 2)
	github.SetPR(secretRepo, "jidoka/"+started["Secret part"].Id, &forge.PR{Number: 5, Merged: true, MergeSHA: strings.Repeat("a", 40), ChangedAt: time.Now()})
	for range started {
		runner.Complete(t, runner.Next(t).RunID, planetest.Succeeded("Done."))
	}
	if all := p.WaitForChildren(t, parent.Id, 3); all[1].Title != "Under the secret part" {
		t.Fatalf("the admin sees %v, want the job under the secret part too", all)
	}
	page := planetest.Must(t, dev.Jobs.GetJob, &jidokav1.GetJobRequest{JobId: parent.Id})
	if len(page.Children) != 1 || page.Children[0].Id != started["Open part"].Id {
		t.Fatalf("children = %v, want only %s", page.Children, started["Open part"].Id)
	}
}

func TestALaterJobThePersonMayNotReadIsLeftOut(t *testing.T) {
	github := homeOnForge(planetest.Repository)
	for _, account := range []string{"2", "3"} {
		github.SetPermission(planetest.Repository, account, forge.PermissionRead)
	}
	github.SetPermission(secretRepo, "3", forge.PermissionRead)
	p := planetest.Start(t, planetest.Options{
		Config:  withHome(planetest.Repository, secretRepo),
		Forges:  github.Forges(),
		Factory: planning(),
	})
	team := p.NewTeam(t)
	dev, reader := p.TokenOf(t, team.Member, identity.ScopeRun), p.TokenOf(t, team.Viewer, identity.ScopeRead)
	runner := p.NewRunner(t, "runner-1")
	parent := p.StartJob(t, planOf("plan", "plan"))
	afterMerge := func(repo, title string) []runnerv1.LinkedJob {
		return []runnerv1.LinkedJob{{Repo: repo, Title: title, Prompt: "Do it"}}
	}
	runner.Complete(t, runner.Next(t).RunID, startsLinked(
		runnerv1.LinkedJob{Repo: planetest.Repository, Title: "Merges", Prompt: "Do it", OnMerge: append(afterMerge(secretRepo, "Secret follow-up"), afterMerge(planetest.Repository, "Open follow-up")...)},
		runnerv1.LinkedJob{Repo: planetest.Repository, Title: "Is cancelled", Prompt: "Do it", OnMerge: afterMerge(secretRepo, "Secret and cancelled")},
	))
	started := startedBy(t, p, parent.Id, 2)
	merges, cancelled := started["Merges"].Id, started["Is cancelled"].Id
	sees := func(when string, person *planetest.Client, want ...string) {
		t.Helper()
		var got []string
		page := planetest.Must(t, person.Jobs.GetJob, &jidokav1.GetJobRequest{JobId: parent.Id})
		for _, child := range page.Children {
			got = append(got, child.Title)
			for _, later := range child.Later {
				got = append(got, strings.TrimSuffix("later: "+later.Title+": "+later.WillNotStart, ": "))
			}
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("%s: linked jobs = %q, want %q", when, got, want)
		}
	}
	sees("while both work", dev, "Merges", "later: Open follow-up", "Is cancelled")
	sees("while both work", reader, "Merges", "later: Secret follow-up", "later: Open follow-up", "Is cancelled", "later: Secret and cancelled")

	planetest.Must(t, p.Operator.Jobs.CancelJob, &jidokav1.CancelJobRequest{JobId: cancelled})
	github.SetPR(planetest.Repository, "jidoka/"+merges, &forge.PR{Number: 5, Merged: true, MergeSHA: strings.Repeat("a", 40), ChangedAt: time.Now()})
	run := runner.Next(t)
	if run.JobID != merges {
		t.Fatalf("run = %+v, want one of %s", run, merges)
	}
	runner.Complete(t, run.RunID, planetest.Succeeded("Done."))
	p.WaitForChildren(t, parent.Id, 4)
	sees("after the merge", dev, "Merges", "Open follow-up", "Is cancelled")
	sees("after the merge", reader, "Merges", "Secret follow-up", "Open follow-up", "Is cancelled", "later: Secret and cancelled: The job before it was cancelled")
}

func TestAFailedTriggerNamesNoRepositoryThePersonMayNotRead(t *testing.T) {
	github := homeOnForge(planetest.Repository)
	github.SetPermission(planetest.Repository, "2", forge.PermissionWrite)
	github.SetPermission(planetest.Repository, "3", forge.PermissionRead)
	github.SetPermission(secretRepo, "3", forge.PermissionRead)
	p := planetest.Start(t, planetest.Options{
		Config:  withHome(planetest.Repository, secretRepo),
		Forges:  github.Forges(),
		Factory: planning(),
	})
	team := p.NewTeam(t)
	dev, reader := p.TokenOf(t, team.Member, identity.ScopeRun), p.TokenOf(t, team.Viewer, identity.ScopeRead)
	runner := p.NewRunner(t, "runner-1")
	parent := planetest.Must(t, dev.Jobs.CreateJob, planOf("plan", "plan")).Job
	runner.Complete(t, runner.Next(t).RunID, startsLinked(runnerv1.LinkedJob{Repo: secretRepo, Title: "Secret work", Prompt: "Do it"}))

	errorFor := func(person *planetest.Client) string {
		t.Helper()
		for deadline := time.Now().Add(soon); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			for _, delivery := range planetest.Must(t, person.Jobs.GetJob, &jidokav1.GetJobRequest{JobId: parent.Id}).Deliveries {
				if delivery.Kind == "trigger" && delivery.LastError != "" {
					return delivery.LastError
				}
			}
		}
		t.Fatal("no trigger failed")
		return ""
	}
	if got := errorFor(dev); strings.Contains(got, secretRepo) || got != "Jidoka could not start a linked job in a repository that it cannot show you" {
		t.Errorf("a person who may not read it sees %q", got)
	}
	if got := errorFor(reader); !strings.Contains(got, secretRepo) {
		t.Errorf("a person who may read it sees %q", got)
	}
}

func TestAGateShowsTheJobsItWouldStart(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planning()})
	runner := p.NewRunner(t, "runner-1")
	waitsWith := func(key string, files map[string]string) []*jidokav1.GateTrigger {
		t.Helper()
		job := p.StartJob(t, planOf("approved", key))
		runner.Complete(t, runner.Next(t).RunID, runnerv1.Completion{
			State: string(runs.Waiting), GateStep: "approve",
			Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve", HeadSHA: "111", Patch: []byte("p"), ControlFiles: files},
		})
		return p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_WAITING).Job.GetGate().GetTriggers()
	}
	gate := waitsWith("gate-shown", map[string]string{
		"jobs.json": `[{"repo":"acme/storefront","title":"Show it","prompt":"Show the currency.","on_merge":[{"repo":"acme/home","prompt":"Document it."}]}]`,
	})
	if len(gate) != 1 {
		t.Fatalf("gate = %v", gate)
	}
	shown := gate[0]
	if shown.Step != "start-work" || shown.From != "jobs.json" || shown.Missing || len(shown.Jobs) != 1 || shown.Jobs[0].Repo != "acme/storefront" || shown.Jobs[0].Prompt != "Show the currency." || len(shown.Jobs[0].OnMerge) != 1 || shown.Jobs[0].OnMerge[0].Repo != "acme/home" {
		t.Fatalf("shown = %v", shown)
	}
	if missing := waitsWith("gate-missing", nil); len(missing) != 1 || !missing[0].Missing || len(missing[0].Jobs) != 0 {
		t.Fatalf("a gate before the file was written shows %v", missing)
	}
}
