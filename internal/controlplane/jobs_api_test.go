package controlplane_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func issueJob(key string, number int32) *jidokav1.CreateJobRequest {
	request := planetest.NewJob(key)
	request.Work = &jidokav1.CreateJobRequest_IssueNumber{IssueNumber: number}
	return request
}

func create(t *testing.T, p *planetest.Plane, request *jidokav1.CreateJobRequest) (*jidokav1.CreateJobResponse, error) {
	t.Helper()
	return planetest.Call(t, p.Operator.Jobs.CreateJob, request)
}

func TestCreateJobOnAnIssue(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	p.GitHub.SetIssue(5, "Broken login", "Login fails on Safari")

	created, err := create(t, p, issueJob("issue-5", 5))
	if err != nil {
		t.Fatal(err)
	}
	if !created.Created || created.Job.Title != "Broken login" || created.Job.Repository != "owner/repo" || created.Job.State != jidokav1.JobState_JOB_STATE_QUEUED || created.Job.CreatedBy != planetest.OperatorName {
		t.Fatalf("created = %v", created)
	}
	if !strings.HasSuffix(created.Job.SourceUrl, "/owner/repo/issues/5") {
		t.Fatalf("source_url = %q", created.Job.SourceUrl)
	}
	if detail := p.Job(t, created.Job.Id); len(detail.History) == 0 || !strings.Contains(detail.History[0].Body, "Login fails on Safari") {
		t.Fatalf("history = %v", detail.History)
	}

	for _, key := range []string{"issue-5", "issue-5-again"} {
		again, err := create(t, p, issueJob(key, 5))
		if err != nil || again.Created || again.Job.Id != created.Job.Id {
			t.Fatalf("repeat with key %q = %v, err = %v", key, again, err)
		}
	}

	p.GitHub.SetIssue(6, "Slow search", "Search takes 9s")
	request := issueJob("issue-6", 6)
	request.Title = "Speed up search"
	titled, err := create(t, p, request)
	if err != nil || titled.Job.Title != "Speed up search" {
		t.Fatalf("titled = %v, err = %v", titled, err)
	}

	p.GitHub.RemoveIssue(404)
	if _, err := create(t, p, issueJob("issue-404", 404)); planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "no issue 404") {
		t.Fatalf("missing issue: err = %v", err)
	}
	p.GitHub.SetIssuePR(7)
	if _, err := create(t, p, issueJob("issue-7", 7)); planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "pull request") {
		t.Fatalf("pull request: err = %v", err)
	}
}

func TestCreateJobTakesEveryOptionForBothKindsOfWork(t *testing.T) {
	empty := ""
	loaded := planetest.Steps(runnerv1.Step{Name: "work", Run: "true"})
	loaded.Pipelines["deploy"] = factory.Pipeline{
		Name:   "deploy",
		Inputs: map[string]factory.Input{"environment": {Description: "Target"}, "notes": {Description: "Notes", Default: &empty}},
		Steps:  []runnerv1.Step{{Name: "deploy", Run: "true"}},
	}
	p := planetest.Start(t, planetest.Options{Factory: loaded})
	p.GitHub.SetIssue(5, "Broken login", "Login fails")

	for name, work := range map[string]func(*jidokav1.CreateJobRequest){
		"prompt": func(r *jidokav1.CreateJobRequest) {
			r.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "Deploy it\n\nNow."}
			r.Title = "Deploy to staging"
		},
		"issue": func(r *jidokav1.CreateJobRequest) {
			r.Work = &jidokav1.CreateJobRequest_IssueNumber{IssueNumber: 5}
			r.Title = "Deploy to staging"
		},
	} {
		request := &jidokav1.CreateJobRequest{
			Key:        "all-" + name,
			Repository: "owner/repo",
			Pipeline:   "deploy",
			BaseBranch: "release/1.2",
			Inputs:     map[string]string{"environment": "staging"},
			Options:    &jidokav1.AgentOptions{Harness: new(" codex "), Model: new(" gpt-5-codex "), Effort: new(" ultra ")},
			RunsOn:     []string{" GPU ", "linux", "gpu"},
		}
		work(request)
		created, err := create(t, p, request)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		job := created.Job
		if job.Title != "Deploy to staging" || job.Pipeline != "deploy" || job.BaseBranch != "release/1.2" || job.Options.GetHarness() != "codex" || job.Options.GetModel() != "gpt-5-codex" || job.Options.GetEffort() != "ultra" ||
			!slices.Equal(job.RunsOn, []string{"gpu", "linux"}) || job.Inputs["environment"] != "staging" || job.Inputs["notes"] != "" {
			t.Fatalf("%s job = %v", name, job)
		}
		if _, hasNotes := job.Inputs["notes"]; !hasNotes {
			t.Fatalf("%s: the input default is missing: %v", name, job.Inputs)
		}
		if _, hasRepo := job.Inputs["repo"]; hasRepo {
			t.Fatalf("%s: inputs carry the repository: %v", name, job.Inputs)
		}
		if fetched := p.Job(t, job.Id).Job; !proto.Equal(fetched, job) {
			t.Fatalf("%s: GetJob = %v, want %v", name, fetched, job)
		}
		list := listed(t, p, &jidokav1.ListJobsRequest{}).Jobs
		if i := slices.IndexFunc(list, func(l *jidokav1.Job) bool { return l.Id == job.Id }); i < 0 || !proto.Equal(list[i], job) {
			t.Fatalf("%s: ListJobs = %v, want %v", name, list, job)
		}
	}
}

func TestListJobsFiltersByStateAndSorts(t *testing.T) {
	clock := planetest.NewClock(time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC))
	spec := gated()
	spec.Name = "gated"
	loaded := planetest.Pipelines(spec, factory.Pipeline{Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "true"}}})
	p := planetest.Start(t, planetest.Options{Factory: loaded, Clock: clock})
	runner := p.NewRunner(t, "runner-1")
	start := func(key, pipeline string) *jidokav1.Job {
		t.Helper()
		clock.Advance(time.Minute)
		request := planetest.NewJob(key)
		request.Pipeline = pipeline
		return p.StartJob(t, request)
	}
	ends := func(key, pipeline string, state jidokav1.JobState, completion runnerv1.Completion) *jidokav1.Job {
		t.Helper()
		job := start(key, pipeline)
		runner.Complete(t, runner.Next(t).RunID, completion)
		return p.WaitForState(t, job.Id, state).Job
	}

	failed := ends("failed", "default", jidokav1.JobState_JOB_STATE_FAILED, broken)
	waiting := ends("waiting", "gated", jidokav1.JobState_JOB_STATE_WAITING, pausedAtTheSpec("Go?"))
	clock.Advance(time.Minute)
	prReady := p.Job(t, opensPR(t, p, runner, "pr-ready", 3)).Job
	done := ends("done", "default", jidokav1.JobState_JOB_STATE_DONE, planetest.Succeeded("Done."))
	running := start("running", "default")
	runner.Next(t)
	queued := start("queued", "default")
	cancelled := start("cancelled", "default")
	if _, err := cancel(t, p, cancelled.Id); err != nil {
		t.Fatal(err)
	}

	ids := func(request *jidokav1.ListJobsRequest) []string {
		t.Helper()
		var found []string
		for _, job := range listed(t, p, request).Jobs {
			found = append(found, job.Id)
		}
		slices.Sort(found)
		return found
	}
	sorted := func(list ...string) []string {
		slices.Sort(list)
		return list
	}
	for name, test := range map[string]struct {
		states     []jidokav1.JobState
		repository string
		want       []string
	}{
		"queued":                {[]jidokav1.JobState{jidokav1.JobState_JOB_STATE_QUEUED}, "", []string{queued.Id}},
		"running":               {[]jidokav1.JobState{jidokav1.JobState_JOB_STATE_RUNNING}, "", []string{running.Id}},
		"queued and running":    {[]jidokav1.JobState{jidokav1.JobState_JOB_STATE_QUEUED, jidokav1.JobState_JOB_STATE_RUNNING}, "", sorted(queued.Id, running.Id)},
		"waiting":               {[]jidokav1.JobState{jidokav1.JobState_JOB_STATE_WAITING}, "", []string{waiting.Id}},
		"waiting and failed":    {[]jidokav1.JobState{jidokav1.JobState_JOB_STATE_WAITING, jidokav1.JobState_JOB_STATE_FAILED}, "", sorted(waiting.Id, failed.Id)},
		"pr ready":              {[]jidokav1.JobState{jidokav1.JobState_JOB_STATE_PR_READY}, "", []string{prReady.Id}},
		"done":                  {[]jidokav1.JobState{jidokav1.JobState_JOB_STATE_DONE}, "", []string{done.Id}},
		"cancelled":             {[]jidokav1.JobState{jidokav1.JobState_JOB_STATE_CANCELLED}, "", []string{cancelled.Id}},
		"no filter lists every": {nil, "", sorted(queued.Id, running.Id, failed.Id, waiting.Id, prReady.Id, done.Id, cancelled.Id)},
		"failed in owner/repo":  {[]jidokav1.JobState{jidokav1.JobState_JOB_STATE_FAILED}, "owner/repo", []string{failed.Id}},
		"another repository":    {nil, "other/repo", nil},
	} {
		if got := ids(&jidokav1.ListJobsRequest{States: test.states, Repository: test.repository}); !slices.Equal(got, test.want) {
			t.Errorf("%s = %v, want %v", name, got, test.want)
		}
	}

	list := listed(t, p, &jidokav1.ListJobsRequest{})
	want := map[string]jidokav1.JobState{
		queued.Id: jidokav1.JobState_JOB_STATE_QUEUED, running.Id: jidokav1.JobState_JOB_STATE_RUNNING, failed.Id: jidokav1.JobState_JOB_STATE_FAILED,
		waiting.Id: jidokav1.JobState_JOB_STATE_WAITING, prReady.Id: jidokav1.JobState_JOB_STATE_PR_READY, done.Id: jidokav1.JobState_JOB_STATE_DONE,
		cancelled.Id: jidokav1.JobState_JOB_STATE_CANCELLED,
	}
	for _, job := range list.Jobs {
		if job.State != want[job.Id] {
			t.Errorf("job %s is %s, want %s", job.Id, job.State, want[job.Id])
		}
	}
	counts := list.Counts
	if counts.Queued != 1 || counts.Running != 1 || counts.Waiting != 1 || counts.Failed != 1 || counts.Cancelled != 1 || counts.Done != 2 || counts.NeedsPerson != 2 {
		t.Errorf("counts = %v", counts)
	}

	if first := list.Jobs[0].Id; first != cancelled.Id {
		t.Errorf("newest first = %s, want %s", first, cancelled.Id)
	}
	clock.Advance(time.Minute)
	if _, err := reply(t, p, done.Id, "One more thing."); err != nil {
		t.Fatal(err)
	}
	byCreated := listed(t, p, &jidokav1.ListJobsRequest{Sort: jidokav1.JobSort_JOB_SORT_CREATED}).Jobs
	byUpdated := listed(t, p, &jidokav1.ListJobsRequest{Sort: jidokav1.JobSort_JOB_SORT_UPDATED}).Jobs
	if byCreated[0].Id != cancelled.Id || byUpdated[0].Id != done.Id {
		t.Errorf("by created first = %s, by updated first = %s; want %s and %s", byCreated[0].Id, byUpdated[0].Id, cancelled.Id, done.Id)
	}
}

func TestListJobsBoardShowsActiveJobsAndTheLatestFinishedOnes(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	active := p.StartJob(t, planetest.NewJob("active"))
	var finished []string
	for i := range 5 {
		job := p.StartJob(t, planetest.NewJob(fmt.Sprintf("finished-%d", i)))
		if _, err := cancel(t, p, job.Id); err != nil {
			t.Fatal(err)
		}
		finished = append(finished, job.Id)
	}
	shown := board()
	shown.DoneLimit = 2
	latest := listed(t, p, shown)
	if len(latest.Jobs) != 3 || latest.Jobs[0].Id != active.Id || latest.Total != 6 || latest.GetDoneTotal() != 5 || latest.GetDoneLimit() != 2 || !latest.HasMore {
		t.Fatalf("board = %v", latest)
	}
	for _, job := range latest.Jobs[1:] {
		if job.State != jidokav1.JobState_JOB_STATE_CANCELLED || !slices.Contains(finished[3:], job.Id) {
			t.Fatalf("board job = %v, want one of the two that ended last", job)
		}
	}
	shown.DoneLimit = 5
	if all := listed(t, p, shown); len(all.Jobs) != 6 || all.HasMore {
		t.Fatalf("board = %v", all)
	}
}

func TestGetJobReturnsTheWholeJobPage(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Steps(runnerv1.Step{Name: "checkout", Run: "true"}, runnerv1.Step{Name: "work", Run: "true"}, runnerv1.Step{Name: "publish", Run: "true"})})
	created := p.StartJob(t, planetest.NewJob("page"))
	p.Queued(t, created.Id)

	queued := p.Job(t, created.Id)
	if len(queued.Steps) != 3 || queued.Steps[1].Name != "work" || len(queued.Runs) != 1 || queued.Runs[0].State != jidokav1.RunState_RUN_STATE_QUEUED || queued.Runs[0].Runner != "" {
		t.Fatalf("queued = %v", queued)
	}

	runner := p.NewRunner(t, "runner-1")
	run := runner.Next(t)
	tokens, cost := int64(900), 0.25
	completion := runnerv1.Completion{
		State:      string(runs.Failed),
		Error:      "step publish: rejected",
		FailedStep: "publish",
		Tokens:     &tokens,
		Cost:       &cost,
		Report:     &runnerv1.Report{Outcome: "failed", Summary: "Could not publish", FailedStep: "publish"},
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "publish", HeadSHA: "111", Patch: []byte("p")},
		Route: &runnerv1.Route{
			Playbook: "bug-fix", PlaybookTitle: "Bug fix", Reason: "The handler returned 500.",
			Principles: []runnerv1.RoutePrinciple{{Name: "fix-root-causes", Title: "Fix root causes"}},
			Checks:     []string{"go test ./..."},
		},
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "step", State: "succeeded", DurationMillis: 1000},
			{Name: "work", Kind: "step", State: "succeeded", DurationMillis: 4000, Tokens: &tokens, Cost: &cost, Agents: []runnerv1.Agent{{Name: "coder", ReportedOptions: runnerv1.ReportedOptions{Harness: "codex", Model: "gpt-5-codex"}, Repeats: []runnerv1.ToolRepeat{{Name: "command_execution", Count: 4, Failed: true}}}}},
			{Name: "publish", Kind: "step", State: "failed", DurationMillis: 500, Error: "rejected"},
		},
	}
	runner.Complete(t, run.RunID, completion)

	detail := p.WaitForState(t, created.Id, jidokav1.JobState_JOB_STATE_FAILED)
	if detail.Job.State != jidokav1.JobState_JOB_STATE_FAILED {
		t.Fatalf("job = %v", detail.Job)
	}
	if len(detail.History) == 0 || detail.History[0].Kind != jidokav1.HistoryKind_HISTORY_KIND_REQUEST || !strings.Contains(detail.History[0].Body, "See ENG-142.") || !slices.ContainsFunc(detail.History, func(e *jidokav1.HistoryEntry) bool {
		return e.Kind == jidokav1.HistoryKind_HISTORY_KIND_MESSAGE || e.Kind == jidokav1.HistoryKind_HISTORY_KIND_REPORT
	}) {
		t.Fatalf("history = %v", detail.History)
	}
	if len(detail.Runs) != 1 {
		t.Fatalf("runs = %v", detail.Runs)
	}
	got := detail.Runs[0]
	if got.State != jidokav1.RunState_RUN_STATE_FAILED || got.Runner != "runner-1" || got.FailedStep != "publish" || !got.HasCheckpoint || got.GetTokens() != 900 || got.GetCostUsd() != 0.25 ||
		got.Report.GetOutcome() != "failed" || got.Report.GetSummary() != "Could not publish" || got.Report.GetFailedStep() != "publish" || got.StartedAt == nil || got.EndedAt == nil {
		t.Fatalf("run = %v", got)
	}
	if len(got.Steps) != 3 || got.Steps[0].Name != "checkout" || got.Steps[0].Kind != jidokav1.StepKind_STEP_KIND_COMMAND || got.Steps[0].State != jidokav1.StepState_STEP_STATE_SUCCEEDED ||
		got.Steps[0].Duration.AsDuration() != time.Second || got.Steps[2].State != jidokav1.StepState_STEP_STATE_FAILED || got.Steps[2].Error != "rejected" {
		t.Fatalf("steps = %v", got.Steps)
	}
	wantRoute := &jidokav1.RunRoute{
		Playbook: "bug-fix", PlaybookTitle: "Bug fix", Reason: "The handler returned 500.",
		Principles: []*jidokav1.RoutePrinciple{{Name: "fix-root-causes", Title: "Fix root causes"}},
		Checks:     []string{"go test ./..."},
	}
	if !proto.Equal(got.Route, wantRoute) {
		t.Fatalf("route = %v, want %v", got.Route, wantRoute)
	}
	if work := got.Steps[1]; work.GetTokens() != 900 || work.GetCostUsd() != 0.25 || len(work.Agents) != 1 || work.Agents[0].Name != "coder" || work.Agents[0].Options.GetHarness() != "codex" || work.Agents[0].Options.GetModel() != "gpt-5-codex" {
		t.Fatalf("work step = %v", work)
	}
	if want := []*jidokav1.ToolRepeat{{Tool: "command_execution", Count: 4, Failed: true}}; len(got.Steps[1].Repeats) != 1 || !proto.Equal(got.Steps[1].Repeats[0], want[0]) {
		t.Fatalf("repeats = %v, want %v", got.Steps[1].Repeats, want)
	}
	if detail.Figures.Tokens != 900 || detail.Figures.GetCostUsd() != 0.25 || detail.Figures.Elapsed == nil {
		t.Fatalf("figures = %v", detail.Figures)
	}
	if detail.Wait != nil || len(detail.Children) != 0 {
		t.Fatalf("detail = %v", detail)
	}

	started, err := rerun(t, p, created.Id)
	if err != nil || started.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("rerun = %v, err = %v", started, err)
	}
	p.Queued(t, created.Id)
	if again := p.Job(t, created.Id); len(again.Runs) != 2 || again.Runs[1].State != jidokav1.RunState_RUN_STATE_QUEUED {
		t.Fatalf("runs = %v", again.Runs)
	}
	if _, err := planetest.Call(t, p.Operator.Jobs.GetJob, &jidokav1.GetJobRequest{JobId: "j_missing"}); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("a missing job: err = %v", err)
	}
}

func TestListRunEventsPagesWithTheCursorAndDecodesData(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner, run := startsARun(t, p)
	eventsAfter := func(runID string, cursor int64) (*jidokav1.ListRunEventsResponse, error) {
		return planetest.Call(t, p.Operator.Runs.ListRunEvents, &jidokav1.ListRunEventsRequest{RunId: runID, AfterCursor: cursor})
	}
	output := []byte("compiling\x00\xff done\n")
	events := []runnerv1.RunEvent{
		{Sequence: 1, Time: "2026-01-02T03:04:05.5Z", Type: "step.started", Message: "name=work"},
		{Sequence: 2, Time: "2026-01-02T03:04:06Z", Type: "process.output", Stream: "stdout", Encoding: "base64", Data: base64.StdEncoding.EncodeToString(output)},
		{Sequence: 3, Type: "process.output", Stream: "stderr", Data: "plain text"},
	}
	for i := 4; i <= 130; i++ {
		events = append(events, runnerv1.RunEvent{Sequence: int64(i), Type: "agent.message"})
	}
	var raw []json.RawMessage
	for _, event := range events {
		encoded, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, encoded)
	}
	for start := 0; start < len(raw); start += runnerv1.MaxRunEventBatch {
		batch := raw[start:min(start+runnerv1.MaxRunEventBatch, len(raw))]
		sendEvents(t, runner, run, batch...)
	}

	first, err := eventsAfter(run, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Events) != 128 || first.NextCursor != 128 {
		t.Fatalf("first page = %d events, next cursor %d", len(first.Events), first.NextCursor)
	}
	started, printed, plain := first.Events[0], first.Events[1], first.Events[2]
	if started.Sequence != 1 || started.Type != "step.started" || started.Message != "name=work" || started.Time.AsTime() != time.Date(2026, 1, 2, 3, 4, 5, 500_000_000, time.UTC) || started.Data != nil {
		t.Fatalf("started = %v", started)
	}
	if printed.Stream != "stdout" || string(printed.Data) != string(output) {
		t.Fatalf("printed = %v, data %q", printed, printed.Data)
	}
	if plain.Stream != "stderr" || string(plain.Data) != "plain text" || plain.Time != nil {
		t.Fatalf("plain = %v", plain)
	}

	second, err := eventsAfter(run, first.NextCursor)
	if err != nil || len(second.Events) != 2 || second.Events[0].Sequence != 129 || second.NextCursor != 130 {
		t.Fatalf("second page = %v, err = %v", second, err)
	}
	last, err := eventsAfter(run, second.NextCursor)
	if err != nil || len(last.Events) != 0 || last.NextCursor != 130 {
		t.Fatalf("last page = %v, err = %v", last, err)
	}
	if _, err := eventsAfter(run, -1); planetest.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("negative cursor: err = %v", err)
	}
	if _, err := eventsAfter("run_missing", 0); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing run: err = %v", err)
	}
}
