package controlplane_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/fakegh"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/forge/forgetest"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/runs"
)

type readAnswer struct {
	repository string
	set        func(*place)
	code       string
}

var readSays = []readAnswer{
	{planetest.Repository, func(at *place) { at.GitHub.SetPermission(2, "read") }, ""},
	{planetest.Repository, func(at *place) { at.GitHub.SetPermission(2, "none") }, "not_found"},
	{elsewhereRepo, func(at *place) { at.GitHub.SetPermission(2, "read") }, "not_found"},
	{planetest.Repository, func(at *place) {
		at.GitHub.SetPermission(2, "read")
		at.GitHub.FailOn("permission", "gh: Server Error (HTTP 502)")
	}, "unavailable"},
}

type readCall struct {
	body        map[string]any
	sees        string
	one, listed bool
}

var readCalls = map[string]func(*testing.T, *place) readCall{
	"tsune.v1.JobService.ListJobs": func(t *testing.T, at *place) readCall {
		return readCall{sees: at.start(t, "read", "default").Id}
	},
	"tsune.v1.JobService.GetJob": func(t *testing.T, at *place) readCall {
		return readCall{body: map[string]any{"jobId": at.start(t, "read", "default").Id}, sees: at.repository, one: true}
	},
	"tsune.v1.JobService.GetGateChange": func(t *testing.T, at *place) readCall {
		return readCall{body: map[string]any{"jobId": at.waiting(t).Id}, sees: "runId", one: true}
	},
	"tsune.v1.JobService.FindJobsByCommit": func(t *testing.T, at *place) readCall {
		commit, job := strings.Repeat("a", 40), at.changed(t, true)
		at.GitHub.SetCommitPRs(commit, fakegh.CommitPR{Repo: planetest.Repository, Number: 7, Merged: true})
		return readCall{body: map[string]any{"repository": at.repository, "commits": []string{commit}}, sees: job.Id, one: true}
	},
	"tsune.v1.JobService.CancelJob": func(t *testing.T, at *place) readCall {
		return readCall{body: map[string]any{"jobId": at.start(t, "read", "default").Id}, sees: at.repository, one: true}
	},
	"tsune.v1.RunService.ListRunEvents": func(t *testing.T, at *place) readCall {
		_, runID := at.failed(t)
		return readCall{body: map[string]any{"runId": runID}, sees: "{", one: true}
	},
	"tsune.v1.RunService.GetRunOutput": func(t *testing.T, at *place) readCall {
		_, runID := at.failed(t)
		return readCall{body: map[string]any{"runId": runID}, sees: "runState", one: true}
	},
	"tsune.v1.RunService.GetRunPatch": func(t *testing.T, at *place) readCall {
		_, runID := at.failed(t)
		return readCall{body: map[string]any{"runId": runID}, sees: "fileName", one: true}
	},
	"tsune.v1.InsightsService.GetStats": func(t *testing.T, at *place) readCall {
		at.start(t, "read", "default")
		return readCall{sees: at.repository}
	},
	"tsune.v1.InsightsService.GetLedger": func(t *testing.T, at *place) readCall {
		at.changed(t, true)
		return readCall{sees: "mergedPullRequests"}
	},
	"tsune.v1.EvalService.GetEval": func(t *testing.T, at *place) readCall {
		return readCall{body: map[string]any{"eval": at.eval(t, at.changed(t, true), "One.")}, sees: "rows", one: true, listed: true}
	},
	"tsune.v1.EvalService.ListEvals": func(t *testing.T, at *place) readCall {
		return readCall{sees: at.eval(t, at.changed(t, true), "One.")}
	},
	"tsune.v1.EvalService.CompareEvals": func(t *testing.T, at *place) readCall {
		job := at.changed(t, true)
		return readCall{body: map[string]any{"evals": []string{at.eval(t, job, "One."), at.eval(t, job, "Two.")}}, sees: job.Id, one: true, listed: true}
	},
	"tsune.v1.AutomationService.ListAutomations": func(t *testing.T, at *place) readCall {
		at.saveAutomation(t)
		return readCall{sees: "nightly"}
	},
	"tsune.v1.AutomationService.DeleteAutomation": func(t *testing.T, at *place) readCall {
		at.saveAutomation(t)
		return readCall{body: map[string]any{"name": "nightly"}, sees: "{}", one: true, listed: true}
	},
	"tsune.v1.RunnerService.ListRunners": func(t *testing.T, at *place) readCall {
		job, _ := at.running(t)
		return readCall{sees: job.Id}
	},
	"tsune.v1.SetupService.ListRepositories": func(t *testing.T, at *place) readCall {
		return readCall{sees: at.repository}
	},
}

func TestEveryReadIsTestedWithoutReadAccessOnTheForge(t *testing.T) {
	for _, method := range planetest.Methods() {
		name := string(method.FullName())
		reads := planetest.ForgePermissionOf(method) == tsunev1.ForgePermission_FORGE_PERMISSION_READ
		if !reads && readCalls[name] != nil {
			t.Errorf("%s reads, but does not declare it", name)
		}
		if reads && readCalls[name] == nil && !method.IsStreamingServer() {
			t.Errorf("%s needs read access on the forge, and no test calls it without", name)
		}
	}
}

func TestAMemberWhoMayReadOnTheForgeReads(t *testing.T)          { checkReads(t, readSays[0]) }
func TestAMemberWhoMayNotReadOnTheForgeDoesNotRead(t *testing.T) { checkReads(t, readSays[1]) }
func TestAMemberWithNoAccountOnTheForgeDoesNotRead(t *testing.T) { checkReads(t, readSays[2]) }
func TestNoMemberReadsWhileTheForgeDoesNotAnswer(t *testing.T)   { checkReads(t, readSays[3]) }

func checkReads(t *testing.T, says readAnswer) {
	for _, method := range planetest.Methods() {
		setUp := readCalls[string(method.FullName())]
		if setUp == nil {
			continue
		}
		t.Run(string(method.Name()), func(t *testing.T) {
			at := newPlace(t, says.repository)
			call := setUp(t, at)
			says.set(at)
			if call.body == nil {
				call.body = map[string]any{}
			}
			answer := at.Member.Post(t, planetest.PathOf(method), call.body)
			if says.code == "" {
				if answer.Status != http.StatusOK || !strings.Contains(answer.Body, call.sees) {
					t.Fatalf("answer = %d: %s, want %q in it", answer.Status, answer.Body, call.sees)
				}
				return
			}
			if call.one {
				want := says.code
				if call.listed {
					want = "not_found"
				}
				if code := answer.Field("code"); code != want {
					t.Fatalf("answer = %d: %s, want %s", answer.Status, answer.Body, want)
				}
			} else if answer.Status != http.StatusOK || strings.Contains(answer.Body, call.sees) {
				t.Fatalf("answer = %d: %s, want it to leave out %q", answer.Status, answer.Body, call.sees)
			}
			if strings.Contains(answer.Body, at.repository) {
				t.Fatalf("the answer names the repository: %s", answer.Body)
			}
		})
	}
}

const secretRepo = "owner/secret"

type twoRepos struct {
	*planetest.Plane
	github       *forgetest.Forge
	dev          *planetest.Client
	open, secret *tsunev1.Job
}

func newTwoRepos(t *testing.T) twoRepos { return newTwoReposWith(t, nil) }

func newTwoReposWith(t *testing.T, loaded *factory.Factory) twoRepos {
	t.Helper()
	github := forgetest.New()
	github.SetPermission(planetest.Repository, "2", forge.PermissionRead)
	p := planetest.Start(t, planetest.Options{
		Config: func(settings *config.Config) {
			settings.GitHub.Repositories = []string{planetest.Repository, secretRepo}
		},
		Factory: loaded,
		Forges:  github.Forges(),
	})
	start := func(repository string) *tsunev1.Job {
		request := planetest.NewJob("in " + repository)
		request.Repository = repository
		return p.StartJob(t, request)
	}
	return twoRepos{Plane: p, github: github, dev: p.TokenOf(t, p.NewTeam(t).Member, identity.ScopeRun), open: start(planetest.Repository), secret: start(secretRepo)}
}

func (p twoRepos) saveSecretAutomation(t *testing.T) {
	t.Helper()
	planetest.Must(t, p.Operator.Automations.CreateAutomation, &tsunev1.CreateAutomationRequest{Name: "nightly", Spec: &tsunev1.AutomationSpec{Repository: secretRepo, Pipeline: "default", Prompt: "The secret prompt"}})
}

func TestListsCountOnlyTheJobsAPersonMayRead(t *testing.T) {
	p := newTwoRepos(t)
	p.Queued(t, p.open.Id, p.secret.Id)
	for _, view := range []tsunev1.JobListView{tsunev1.JobListView_JOB_LIST_VIEW_LIST, tsunev1.JobListView_JOB_LIST_VIEW_BOARD} {
		list := planetest.Must(t, p.dev.Jobs.ListJobs, &tsunev1.ListJobsRequest{View: view})
		if len(list.Jobs) != 1 || list.Jobs[0].Id != p.open.Id || list.Total != 1 || list.Counts.Queued != 1 {
			t.Fatalf("%v = %+v; want the one job", view, list)
		}
		if list = planetest.Must(t, p.dev.Jobs.ListJobs, &tsunev1.ListJobsRequest{View: view, Repository: secretRepo}); len(list.Jobs) != 0 || list.Total != 0 || len(list.Sources) != 0 {
			t.Fatalf("%v of owner/secret = %+v; want nothing", view, list)
		}
		if all := planetest.Must(t, p.Operator.Jobs.ListJobs, &tsunev1.ListJobsRequest{View: view}); all.Total != 2 {
			t.Fatalf("the operator's %v has %d jobs, want 2", view, all.Total)
		}
	}
}

func TestARepeatedKeyDoesNotShowAJobThePersonMayNotRead(t *testing.T) {
	p := newTwoRepos(t)
	p.github.SetPermission(planetest.Repository, "2", forge.PermissionWrite)
	if created, err := planetest.Call(t, p.dev.Jobs.CreateJob, planetest.NewJob("in "+secretRepo)); err == nil && created.Job.Repository == secretRepo || err != nil && strings.Contains(err.Error(), secretRepo) {
		t.Fatalf("the job = %+v, %v; want nothing of owner/secret", created, err)
	}
}

func TestARunnerCountsTheJobsAPersonMayNotRead(t *testing.T) {
	at := newPlace(t, planetest.Repository)
	at.running(t)
	answer := at.Member.Post(t, "/api/tsune.v1.RunnerService/ListRunners", map[string]any{})
	var fleet struct {
		Runners []struct {
			Jobs       []json.RawMessage
			HiddenJobs int
		}
	}
	if err := json.Unmarshal([]byte(answer.Body), &fleet); err != nil || len(fleet.Runners) != 1 || len(fleet.Runners[0].Jobs) != 0 || fleet.Runners[0].HiddenJobs != 1 {
		t.Fatalf("answer = %s, %v; want one hidden job", answer.Body, err)
	}
}

func TestStreamsShowOnlyTheJobsAPersonMayRead(t *testing.T) {
	p := newTwoRepos(t)
	p.Queued(t, p.open.Id, p.secret.Id)
	if unread, err := planetest.Watch(t, p.dev.Jobs.WatchJob, &tsunev1.WatchJobRequest{JobId: p.secret.Id}).End(); planetest.CodeOf(err) != connect.CodeNotFound || len(unread) != 0 {
		t.Fatalf("watching the secret job = %v, %v, want not found", unread, err)
	}
	all := planetest.Watch(t, p.dev.Jobs.WatchJobs, &tsunev1.WatchJobsRequest{})
	all.Next(func(message *tsunev1.WatchJobsResponse) bool { return message.JobId == "" })
	one := planetest.Watch(t, p.dev.Jobs.WatchJob, &tsunev1.WatchJobRequest{JobId: p.open.Id})
	one.Next(func(message *tsunev1.WatchJobResponse) bool { return message.Event == nil })
	for _, id := range []string{p.secret.Id, p.open.Id} {
		planetest.Must(t, p.Operator.Jobs.CancelJob, &tsunev1.CancelJobRequest{JobId: id})
	}
	if named := all.Next(func(message *tsunev1.WatchJobsResponse) bool { return message.JobId != "" }).JobId; named != p.open.Id {
		t.Fatalf("the stream names %s, want only %s", named, p.open.Id)
	}
	one.Next(func(message *tsunev1.WatchJobResponse) bool { return message.Event != nil })

	p.github.SetPermission(planetest.Repository, "2", forge.PermissionNone)
	planetest.Must(t, p.Operator.Jobs.RerunJob, &tsunev1.RerunJobRequest{JobId: p.open.Id})
	if _, err := one.End(); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("the stream ended with %v, want not found once access is lost", err)
	}
}

func TestAWriteToAHiddenJobDoesNotTellItsState(t *testing.T) {
	p := newTwoRepos(t)
	for method, body := range map[string]map[string]any{
		"RerunJob": {}, "ForkJob": {"key": "fork"}, "ReplyJob": {"message": "Hello"}, "ApproveGate": {}, "DenyGate": {}, "SendBackGate": {}, "MergePullRequest": {}, "CancelJob": {},
	} {
		body["jobId"] = p.secret.Id
		if answer := p.dev.Post(t, "/api/tsune.v1.JobService/"+method, body); answer.Field("code") != "not_found" {
			t.Errorf("%s = %s, want not_found", method, answer.Body)
		}
	}
}

type remembersWhoReads struct {
	*forgetest.Forge
	down atomic.Bool
}

func (f *remembersWhoReads) Permission(context.Context, forge.RepoRef, forge.Account) (forge.Permission, error) {
	if f.down.Load() {
		return "", forge.Classify(forge.Transient, errors.New("bad gateway"))
	}
	return forge.PermissionRead, nil
}

func (f *remembersWhoReads) Reads(context.Context, forge.RepoRef, forge.Account) (bool, error) {
	return true, nil
}

func TestARefusedWriteSaysWhyWhileTheLastAnswerLetsThePersonRead(t *testing.T) {
	github := &remembersWhoReads{Forge: forgetest.New()}
	p := planetest.Start(t, planetest.Options{Forges: forge.Forges{forge.GitHubHost: github}})
	member := p.NewTeam(t).Member
	job := p.StartJob(t, planetest.NewJob("failed"))
	runner := p.NewRunner(t, "runner-1")
	runner.Complete(t, runner.Next(t).RunID, runnerv1.Completion{State: string(runs.Failed), Error: "it broke"})
	call := func(method string) string {
		return member.Post(t, "/api/tsune.v1.JobService/"+method, map[string]any{"jobId": job.Id}).Body
	}
	if answer := call("GetJob"); !strings.Contains(answer, planetest.Repository) {
		t.Fatalf("GetJob = %s, want the job", answer)
	}
	github.down.Store(true)
	if answer := call("RerunJob"); !strings.Contains(answer, "unavailable") || !strings.Contains(answer, "Tsune will not run a job again in owner/repo") {
		t.Fatalf("RerunJob = %s, want why", answer)
	}
}

func TestAnAutomationIsActedOnOnlyByWhoMayReadItsRepository(t *testing.T) {
	for _, says := range []struct {
		name       string
		permission forge.Permission
		err        error
		code       connect.Code
	}{
		{"who may read it", forge.PermissionRead, nil, 0},
		{"who may not", forge.PermissionNone, nil, connect.CodeNotFound},
		{"the forge does not answer about", "", forge.Classify(forge.Transient, errors.New("bad gateway")), connect.CodeUnavailable},
	} {
		for _, action := range []string{"change an automation", "run an automation"} {
			t.Run(action+" by someone "+says.name, func(t *testing.T) {
				p := newTwoRepos(t)
				p.saveSecretAutomation(t)
				p.github.PermissionFunc = func(_ context.Context, repo forge.RepoRef, _ forge.Account) (forge.Permission, error) {
					if repo.Name == "secret" {
						return says.permission, says.err
					}
					return forge.PermissionWrite, nil
				}
				p.Log.Forget()

				var err error
				if action == "run an automation" {
					_, err = planetest.Call(t, p.dev.Automations.RunAutomation, &tsunev1.RunAutomationRequest{Name: "nightly", Repository: new(planetest.Repository)})
				} else {
					_, err = planetest.Call(t, p.dev.Automations.UpdateAutomation, &tsunev1.UpdateAutomationRequest{Name: "nightly", Spec: &tsunev1.AutomationSpec{Repository: planetest.Repository, Pipeline: "default", Prompt: "Mine now"}})
				}
				if planetest.CodeOf(err) != says.code || err != nil && strings.Contains(err.Error(), "secret") {
					t.Fatalf("err = %v, want %v and nothing of owner/secret", err, says.code)
				}
				refused := false
				for _, record := range p.Log.Audit(writeRefused) {
					refused = refused || record.Attempted == action && record.Repo == secretRepo
				}
				if refused != (says.code != 0) {
					t.Fatalf("audit = %s, want the refusal %v", p.Log, says.code != 0)
				}
				saved := planetest.Must(t, p.Operator.Automations.ListAutomations, &tsunev1.ListAutomationsRequest{}).Automations
				if len(saved) != 1 {
					t.Fatalf("automations = %v, want one", saved)
				}
				if moved := saved[0].Spec.Repository == planetest.Repository; moved != (says.code == 0 && action == "change an automation") {
					t.Fatalf("the automation is of %s now", saved[0].Spec.Repository)
				}
				if started := planetest.Must(t, p.Operator.Jobs.ListJobs, &tsunev1.ListJobsRequest{}).Total == 3; started != (says.code == 0 && action == "run an automation") {
					t.Fatalf("a job was started: %v", started)
				}
			})
		}
	}
}

func TestRunningAnAutomationDoesNotShowAHiddenJob(t *testing.T) {
	p := newTwoRepos(t)
	p.saveSecretAutomation(t)
	planetest.Must(t, p.Operator.Automations.RunAutomation, &tsunev1.RunAutomationRequest{Name: "nightly"})
	planetest.Must(t, p.Operator.Automations.UpdateAutomation, &tsunev1.UpdateAutomationRequest{Name: "nightly", Spec: &tsunev1.AutomationSpec{Repository: planetest.Repository, Pipeline: "default", Prompt: "Look"}})
	p.github.SetPermission(planetest.Repository, "2", forge.PermissionWrite)
	if _, err := planetest.Call(t, p.dev.Automations.RunAutomation, &tsunev1.RunAutomationRequest{Name: "nightly"}); planetest.CodeOf(err) != connect.CodeNotFound || strings.Contains(err.Error(), "secret") {
		t.Fatalf("err = %v, want not found", err)
	}
}
