package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// readSays is what the forge answers about the member who reads, the member
// "dev" of teamSessions. The code is how a method that is asked for one thing
// refuses them, and empty lets them read it.
var readSays = []struct {
	name string
	set  func(*fixture)
	code string
}{
	{"who may read", func(f *fixture) { f.github.SetPermission(2, "read") }, ""},
	{"who may not", func(f *fixture) { f.github.SetPermission(2, "none") }, "not_found"},
	{"who has no account there", func(f *fixture) {
		f.github.SetPermission(2, "read")
		f.server.access.People = unlinkedPeople{f.server.access.People}
	}, "not_found"},
	{"the forge does not answer about", func(f *fixture) {
		f.github.SetPermission(2, "read")
		f.github.FailOn("permission", "gh: Server Error (HTTP 502)")
	}, "unavailable"},
}

// readCall is a call of a method that reads, and what its answer has of the
// repository owner/repo. A call for one thing has an ID or a name in it, which
// a refusal may repeat. One that is listed is looked for among what the caller
// may read, so it is not found when the forge does not answer either.
type readCall struct {
	body        map[string]any
	sees        string
	one, listed bool
}

// readCalls set up what each method that reads shows. The two streams have a test
// of their own.
var readCalls = map[string]func(*testing.T, *fixture) readCall{
	"jidoka.v1.JobService.ListJobs": func(t *testing.T, f *fixture) readCall {
		return readCall{sees: f.assign(t, "read").ID}
	},
	"jidoka.v1.JobService.GetJob": func(t *testing.T, f *fixture) readCall {
		return readCall{body: map[string]any{"jobId": f.assign(t, "read").ID}, sees: "owner/repo", one: true}
	},
	"jidoka.v1.JobService.CancelJob": func(t *testing.T, f *fixture) readCall {
		return readCall{body: map[string]any{"jobId": f.assign(t, "read").ID}, sees: "owner/repo", one: true}
	},
	"jidoka.v1.RunService.ListRunEvents": func(t *testing.T, f *fixture) readCall {
		return readCall{body: map[string]any{"runId": f.endedRun(t)}, sees: "{", one: true}
	},
	"jidoka.v1.RunService.GetRunOutput": func(t *testing.T, f *fixture) readCall {
		return readCall{body: map[string]any{"runId": f.endedRun(t)}, sees: "runState", one: true}
	},
	"jidoka.v1.RunService.GetRunPatch": func(t *testing.T, f *fixture) readCall {
		return readCall{body: map[string]any{"runId": f.patchedRun(t)}, sees: "fileName", one: true}
	},
	"jidoka.v1.InsightsService.GetStats": func(t *testing.T, f *fixture) readCall {
		f.assign(t, "read")
		return readCall{sees: "owner/repo"}
	},
	"jidoka.v1.InsightsService.GetLedger": func(t *testing.T, f *fixture) readCall {
		f.mergedJob(t)
		return readCall{sees: "mergedPullRequests"}
	},
	"jidoka.v1.EvalService.GetEval": func(t *testing.T, f *fixture) readCall {
		return readCall{body: map[string]any{"eval": f.startedEval(t)}, sees: "rows", one: true, listed: true}
	},
	"jidoka.v1.EvalService.ListEvals": func(t *testing.T, f *fixture) readCall {
		return readCall{sees: f.startedEval(t)}
	},
	"jidoka.v1.EvalService.CompareEvals": func(t *testing.T, f *fixture) readCall {
		job := f.mergedJob(t)
		return readCall{body: map[string]any{"evals": []string{f.evalOf(t, job, "One."), f.evalOf(t, job, "Two.")}}, sees: job, one: true, listed: true}
	},
	"jidoka.v1.AutomationService.ListAutomations": func(t *testing.T, f *fixture) readCall {
		f.saveAutomation(t)
		return readCall{sees: "nightly"}
	},
	"jidoka.v1.AutomationService.DeleteAutomation": func(t *testing.T, f *fixture) readCall {
		f.saveAutomation(t)
		return readCall{body: map[string]any{"name": "nightly"}, sees: "{}", one: true, listed: true}
	},
	"jidoka.v1.RunnerService.ListRunners": func(t *testing.T, f *fixture) readCall {
		return readCall{sees: f.runningJob(t)}
	},
	"jidoka.v1.SetupService.ListRepositories": func(t *testing.T, f *fixture) readCall {
		f.connect(t)
		return readCall{sees: "owner/repo"}
	},
}

func (f *fixture) endedRun(t *testing.T) string {
	t.Helper()
	history, err := f.runs.ForJob(t.Context(), f.failedJob(t))
	if err != nil || len(history) == 0 {
		t.Fatalf("runs = %v, err = %v", history, err)
	}
	return history[0].ID
}

func (f *fixture) patchedRun(t *testing.T) string {
	t.Helper()
	job := f.endRun(t, runnerv1.Completion{State: string(runs.Failed), FailedStep: "work", Error: "it broke", Patch: []byte("diff")})
	history, err := f.runs.ForJob(t.Context(), job)
	if err != nil || len(history) == 0 {
		t.Fatalf("runs = %v, err = %v", history, err)
	}
	return history[0].ID
}

func (f *fixture) runningJob(t *testing.T) string {
	t.Helper()
	job := f.assign(t, "running")
	advance(t, f.server.engine, job.ID)
	f.mustNextRun(t, f.token, stepsHello)
	return job.ID
}

func (f *fixture) mergedJob(t *testing.T) string {
	t.Helper()
	job, merged := f.assign(t, "merged"), time.Now()
	f.finishWithChange(t, job.ID, strings.Repeat("f", 40))
	if _, _, err := f.store.Apply(t.Context(), job.ID, jobs.RunAgain{}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.store.Apply(t.Context(), job.ID, jobstest.RunEnd{State: jobs.Done, PRNumber: 7, MergedAt: &merged}.Ended()); err != nil {
		t.Fatal(err)
	}
	return job.ID
}

func (f *fixture) startedEval(t *testing.T) string {
	t.Helper()
	return f.evalOf(t, f.mergedJob(t), "The candidate.")
}

func (f *fixture) evalOf(t *testing.T, job, description string) string {
	t.Helper()
	files := map[string]string{"pipelines/default.yaml": "description: " + description + "\nsteps:\n  - name: work\n    run: candidate.sh\n"}
	started, err := f.evalClient().StartEval(t.Context(), withToken(connect.NewRequest(&jidokav1.StartEvalRequest{FactoryFiles: files, JobIds: []string{job}}), f.token))
	if err != nil {
		t.Fatal(err)
	}
	return started.Msg.Eval
}

// A method that reads shows what is of a repository only to someone the forge
// lets read it. One thing they may not read is not found, as one that is not
// there.
func TestAReadNeedsReadAccessOnTheForge(t *testing.T) {
	for _, method := range contractMethods() {
		name := string(method.FullName())
		if methodForgePermission(method) != jidokav1.ForgePermission_FORGE_PERMISSION_READ {
			if readCalls[name] != nil {
				t.Errorf("%s reads, but does not declare it", name)
			}
			continue
		}
		if method.IsStreamingServer() {
			continue
		}
		setUp := readCalls[name]
		if setUp == nil {
			t.Errorf("%s needs read access on the forge, and no test calls it without", name)
			continue
		}
		for _, says := range readSays {
			t.Run(string(method.Name())+" by a member "+says.name, func(t *testing.T) {
				f := newFixture(t)
				_, member, _ := f.teamSessions(t)
				f.github.SetAccount(2, "dev")
				call := setUp(t, f)
				says.set(f)
				if call.body == nil {
					call.body = map[string]any{}
				}
				response := curl(t, f.http.Config.Handler, http.MethodPost, f.http.URL+procedureOf(method), "", call.body, member)
				answer := response.Body.String()
				if says.code == "" {
					if response.Code != http.StatusOK || !strings.Contains(answer, call.sees) {
						t.Fatalf("answer = %d: %s, want %q in it", response.Code, answer, call.sees)
					}
					return
				}
				if call.one {
					want := says.code
					if call.listed {
						want = "not_found"
					}
					if code := decodeField(t, response.Body.Bytes(), "code"); code != want {
						t.Fatalf("answer = %d: %s, want %s", response.Code, answer, want)
					}
				} else if response.Code != http.StatusOK || strings.Contains(answer, call.sees) {
					t.Fatalf("answer = %d: %s, want it to leave out %q", response.Code, answer, call.sees)
				}
				if strings.Contains(answer, "owner/repo") {
					t.Fatalf("the answer names the repository: %s", answer)
				}
			})
		}
	}
}

// twoRepos has the member dev, who may read owner/repo and not owner/secret, and
// a job in each.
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

// Totals and counts are of the jobs a person may read too, in each view, and so is
// what a token of theirs reads through MCP.
func TestListsCountOnlyTheJobsAPersonMayRead(t *testing.T) {
	f := newFixture(t)
	dev, open, secret := f.twoRepos(t)
	for _, view := range []jidokav1.JobListView{jidokav1.JobListView_JOB_LIST_VIEW_LIST, jidokav1.JobListView_JOB_LIST_VIEW_BOARD} {
		list, err := f.listJobs(t, dev, &jidokav1.ListJobsRequest{View: view})
		if err != nil || len(list.Jobs) != 1 || list.Jobs[0].Id != open.Id || list.Total != 1 || list.Counts.Queued != 1 {
			t.Fatalf("%v = %+v, %v; want the one job", view, list, err)
		}
		if list, err = f.listJobs(t, dev, &jidokav1.ListJobsRequest{View: view, Repository: "owner/secret"}); err != nil || len(list.Jobs) != 0 || list.Total != 0 || len(list.Sources) != 0 {
			t.Fatalf("%v of owner/secret = %+v, %v; want nothing", view, list, err)
		}
		if all := f.jobList(t, &jidokav1.ListJobsRequest{View: view}); all.Total != 2 {
			t.Fatalf("the operator's %v has %d jobs, want 2", view, all.Total)
		}
	}
	call := func(tool string, arguments map[string]any) string {
		return curl(t, f.http.Config.Handler, http.MethodPost, f.http.URL+"/mcp", dev, map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": arguments},
		}).Body.String()
	}
	for _, tool := range []string{"list_jobs", "get_stats"} {
		if answer := call(tool, map[string]any{}); !strings.Contains(answer, "owner/repo") || strings.Contains(answer, "owner/secret") {
			t.Fatalf("%s = %s, want owner/repo alone", tool, answer)
		}
	}
	if answer := call("get_job", map[string]any{"job_id": secret.Id}); !strings.Contains(answer, "not_found") || strings.Contains(answer, "owner/secret") {
		t.Fatalf("get_job = %s, want not_found", answer)
	}
}

// Another person's key is not a way to read the job it started.
func TestARepeatedKeyDoesNotShowAJobThePersonMayNotRead(t *testing.T) {
	f := newFixture(t)
	dev, _, _ := f.twoRepos(t)
	fake := forgetest.New()
	fake.SetPermission("owner/repo", "2", forge.PermissionWrite)
	f.server.forges = fake.Forges()
	request := promptJob("in owner/secret")
	request.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "Do it"}
	if created, err := f.createJob(t, dev, request); err == nil && created.Job.Repository == "owner/secret" || err != nil && strings.Contains(err.Error(), "owner/secret") {
		t.Fatalf("the job = %+v, %v; want nothing of owner/secret", created, err)
	}
}

// A runner's slots still show as taken.
func TestARunnerCountsTheJobsAPersonMayNotRead(t *testing.T) {
	f := newFixture(t)
	_, member, _ := f.teamSessions(t)
	f.runningJob(t)
	response := curl(t, f.http.Config.Handler, http.MethodPost, f.http.URL+"/api/jidoka.v1.RunnerService/ListRunners", "", map[string]any{}, member)
	var answer struct {
		Runners []struct {
			Jobs       []json.RawMessage
			HiddenJobs int
		}
	}
	if err := json.Unmarshal(response.Body.Bytes(), &answer); err != nil || len(answer.Runners) != 1 || len(answer.Runners[0].Jobs) != 0 || answer.Runners[0].HiddenJobs != 1 {
		t.Fatalf("answer = %s, %v; want one hidden job", response.Body, err)
	}
}

// The streams name only jobs the person may read, and WatchJob ends once they
// lose access.
func TestStreamsShowOnlyTheJobsAPersonMayRead(t *testing.T) {
	f := newFixture(t)
	dev, open, secret := f.twoRepos(t)
	all := readStream(t, func(ctx context.Context) (*connect.ServerStreamForClient[jidokav1.WatchJobsResponse], error) {
		return f.streamClient().WatchJobs(ctx, withToken(connect.NewRequest(&jidokav1.WatchJobsRequest{}), dev))
	})
	watch := func(id string) *messages[jidokav1.WatchJobResponse] {
		return readStream(t, func(ctx context.Context) (*connect.ServerStreamForClient[jidokav1.WatchJobResponse], error) {
			return f.streamClient().WatchJob(ctx, withToken(connect.NewRequest(&jidokav1.WatchJobRequest{JobId: id}), dev))
		})
	}
	if err := watch(secret.Id).ends(); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("watching the secret job = %v, want not found", err)
	}
	one := watch(open.Id)
	one.next()
	all.next()
	for _, id := range []string{secret.Id, open.Id} {
		if _, err := f.cancelJob(t, id, f.token); err != nil {
			t.Fatal(err)
		}
	}
	if got := all.next().message.JobId; got != open.Id {
		t.Fatalf("the stream names %s, want only %s", got, open.Id)
	}
	one.next()

	f.server.mu.Lock()
	f.server.forges = forgetest.New().Forges()
	f.server.mu.Unlock()
	if _, err := f.rerunJob(t, open.Id, "", f.token); err != nil {
		t.Fatal(err)
	}
	if err := one.ends(); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("the stream ended with %v, want not found once access is lost", err)
	}
}

// What a job's state allows does not tell that the job is there.
func TestAWriteToAHiddenJobDoesNotTellItsState(t *testing.T) {
	f := newFixture(t)
	dev, _, secret := f.twoRepos(t)
	for method, body := range map[string]map[string]any{
		"RerunJob": {}, "ReplyJob": {"message": "Hello"}, "ApproveGate": {}, "DenyGate": {}, "MergePullRequest": {}, "CancelJob": {},
	} {
		body["jobId"] = secret.Id
		response := curl(t, f.http.Config.Handler, http.MethodPost, f.http.URL+"/api/jidoka.v1.JobService/"+method, dev, body)
		if code := decodeField(t, response.Body.Bytes(), "code"); code != "not_found" {
			t.Errorf("%s = %s, want not_found", method, response.Body)
		}
	}
}

// Someone who could read a job a moment ago is told why they cannot write while
// the forge is down.
func TestARefusedWriteSaysWhyWhileTheLastAnswerLetsThePersonRead(t *testing.T) {
	f := newFixture(t)
	_, member, _ := f.teamSessions(t)
	f.github.SetAccount(2, "dev")
	id := f.failedJob(t)
	call := func(method string) string {
		return curl(t, f.http.Config.Handler, http.MethodPost, f.http.URL+"/api/jidoka.v1.JobService/"+method, "", map[string]any{"jobId": id}, member).Body.String()
	}
	f.github.SetPermission(2, "read")
	if answer := call("GetJob"); !strings.Contains(answer, "owner/repo") {
		t.Fatalf("GetJob = %s, want the job", answer)
	}
	f.server.access.Forges = func() forge.Forges { return forge.Forges{forge.GitHubHost: readsButNoAnswer{forgetest.New()}} }
	if answer := call("RerunJob"); !strings.Contains(answer, "unavailable") || !strings.Contains(answer, "Jidoka will not run a job again in owner/repo") {
		t.Fatalf("RerunJob = %s, want why", answer)
	}
}

// readsButNoAnswer is a forge that is down, whose last answer still lets everyone
// read.
type readsButNoAnswer struct{ *forgetest.Forge }

func (readsButNoAnswer) Permission(context.Context, forge.RepoRef, forge.Account) (forge.Permission, error) {
	return "", forge.Classify(forge.Transient, errors.New("bad gateway"))
}

func (readsButNoAnswer) Reads(context.Context, forge.RepoRef, forge.Account) (bool, error) {
	return true, nil
}

// An automation of a repository the caller may not read is not found, also when
// the call names another that they may write to. Reading the one it leaves is
// enough to move it.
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
				f := newFixture(t)
				dev, _, _ := f.twoRepos(t)
				spec := automationSpec("The secret prompt")
				spec.Repository = "owner/secret"
				if _, err := f.createAutomation(t, "nightly", spec); err != nil {
					t.Fatal(err)
				}
				fake := forgetest.New()
				fake.PermissionFunc = func(_ context.Context, repo forge.RepoRef, _ forge.Account) (forge.Permission, error) {
					if repo.Name == "secret" {
						return says.permission, says.err
					}
					return forge.PermissionWrite, nil
				}
				f.server.forges = fake.Forges()
				var audit bytes.Buffer
				f.server.auditLog = newAuditLogger(&audit)

				var err error
				if action == "run an automation" {
					_, err = f.automationClient().RunAutomation(t.Context(), withToken(connect.NewRequest(&jidokav1.RunAutomationRequest{Name: "nightly", Repository: new("owner/repo")}), dev))
				} else {
					_, err = f.automationClient().UpdateAutomation(t.Context(), withToken(connect.NewRequest(&jidokav1.UpdateAutomationRequest{Name: "nightly", Spec: automationSpec("Mine now")}), dev))
				}
				if codeOf(err) != says.code || err != nil && strings.Contains(err.Error(), "secret") {
					t.Fatalf("err = %v, want %v and nothing of owner/secret", err, says.code)
				}
				refused := strings.Contains(audit.String(), `"attempted":"`+action+`","repository":"owner/secret"`)
				if refused != (says.code != 0) {
					t.Fatalf("audit = %s, want the refusal %v", audit.String(), says.code != 0)
				}
				saved, err := f.server.schedule.Automation(t.Context(), "nightly")
				if err != nil {
					t.Fatal(err)
				}
				if moved := saved.Repo == "owner/repo"; moved != (says.code == 0 && action == "change an automation") {
					t.Fatalf("the automation is of %s now", saved.Repo)
				}
				if started := f.jobList(t, &jidokav1.ListJobsRequest{}).Total == 3; started != (says.code == 0 && action == "run an automation") {
					t.Fatalf("a job was started: %v", started)
				}
			})
		}
	}
}

// Running an automation returns the job it still has, which may be of the
// repository it was in before.
func TestRunningAnAutomationDoesNotShowAHiddenJob(t *testing.T) {
	f := newFixture(t)
	dev, _, _ := f.twoRepos(t)
	spec := automationSpec("The secret prompt")
	spec.Repository = "owner/secret"
	if _, err := f.createAutomation(t, "nightly", spec); err != nil {
		t.Fatal(err)
	}
	run := func(token string) error {
		_, err := f.automationClient().RunAutomation(t.Context(), withToken(connect.NewRequest(&jidokav1.RunAutomationRequest{Name: "nightly"}), token))
		return err
	}
	if err := run(f.token); err != nil {
		t.Fatal(err)
	}
	if _, err := f.updateAutomation(t, "nightly", automationSpec("Look")); err != nil {
		t.Fatal(err)
	}
	fake := forgetest.New()
	fake.SetPermission("owner/repo", "2", forge.PermissionWrite)
	f.server.forges = fake.Forges()
	if err := run(dev); codeOf(err) != connect.CodeNotFound || strings.Contains(err.Error(), "secret") {
		t.Fatalf("err = %v, want not found", err)
	}
}
