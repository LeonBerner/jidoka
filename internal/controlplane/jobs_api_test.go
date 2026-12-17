package controlplane

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func issueJob(key string, number int32) *jidokav1.CreateJobRequest {
	request := promptJob(key)
	request.Work = &jidokav1.CreateJobRequest_IssueNumber{IssueNumber: number}
	return request
}

func TestCreateJobOnAnIssue(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	f.github.SetIssue(5, "Broken login", "Login fails on Safari")

	created, err := f.createJob(t, f.token, issueJob("issue-5", 5))
	if err != nil {
		t.Fatal(err)
	}
	if !created.Created || created.Job.Title != "Broken login" || created.Job.Repository != "owner/repo" || created.Job.State != jidokav1.JobState_JOB_STATE_QUEUED || created.Job.CreatedBy != "runner-1" {
		t.Fatalf("created = %v", created)
	}
	if !strings.HasSuffix(created.Job.SourceUrl, "/owner/repo/issues/5") {
		t.Fatalf("source_url = %q", created.Job.SourceUrl)
	}
	job, err := f.store.Job(t.Context(), created.Job.Id)
	if err != nil || job.IssueNumber != 5 {
		t.Fatalf("job = %+v, err = %v", job, err)
	}
	if detail := f.jobDetail(t, created.Job.Id); len(detail.History) == 0 || !strings.Contains(detail.History[0].Body, "Login fails on Safari") {
		t.Fatalf("history = %v", detail.History)
	}

	// The same key, and the same issue under another key, find the job.
	for _, key := range []string{"issue-5", "issue-5-again"} {
		again, err := f.createJob(t, f.token, issueJob(key, 5))
		if err != nil || again.Created || again.Job.Id != created.Job.Id {
			t.Fatalf("repeat with key %q = %v, err = %v", key, again, err)
		}
	}

	// A title in the request names the job in place of the issue's.
	f.github.SetIssue(6, "Slow search", "Search takes 9s")
	request := issueJob("issue-6", 6)
	request.Title = "Speed up search"
	titled, err := f.createJob(t, f.token, request)
	if err != nil || titled.Job.Title != "Speed up search" {
		t.Fatalf("titled = %v, err = %v", titled, err)
	}

	// An issue that does not exist, and a pull request, are INVALID_ARGUMENT.
	f.github.RemoveIssue(404)
	if _, err := f.createJob(t, f.token, issueJob("issue-404", 404)); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "no issue 404") {
		t.Fatalf("missing issue: err = %v", err)
	}
	f.github.SetIssuePR(7)
	if _, err := f.createJob(t, f.token, issueJob("issue-7", 7)); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "pull request") {
		t.Fatalf("pull request: err = %v", err)
	}
}

// What the two handlers CreateJob replaces accepted is all there: both kinds of
// work take a pipeline, a base branch, inputs, a harness, a model and runs_on.
func TestCreateJobTakesEveryOptionForBothKindsOfWork(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	f.github.SetIssue(5, "Broken login", "Login fails")
	empty := ""
	f.server.factory.Pipelines["deploy"] = factory.Pipeline{
		Name:   "deploy",
		Inputs: map[string]factory.Input{"environment": {Description: "Target"}, "notes": {Description: "Notes", Default: &empty}},
		Steps:  []runnerv1.Step{{Name: "deploy", Run: "true"}},
	}
	f.server.intake.Update("default", []string{"owner/repo"}, f.server.factory.Pipeline)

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
			Harness:    " codex ",
			Model:      " gpt-5-codex ",
			RunsOn:     []string{" GPU ", "linux", "gpu"},
		}
		work(request)
		created, err := f.createJob(t, f.token, request)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		job := created.Job
		if job.Title != "Deploy to staging" || job.Pipeline != "deploy" || job.BaseBranch != "release/1.2" || job.Harness != "codex" || job.Model != "gpt-5-codex" ||
			!slices.Equal(job.RunsOn, []string{"gpu", "linux"}) || job.Inputs["environment"] != "staging" || job.Inputs["notes"] != "" {
			t.Fatalf("%s job = %v", name, job)
		}
		if _, hasNotes := job.Inputs["notes"]; !hasNotes {
			t.Fatalf("%s: the input default is missing: %v", name, job.Inputs)
		}
		if _, hasRepo := job.Inputs["repo"]; hasRepo {
			t.Fatalf("%s: inputs carry the repository: %v", name, job.Inputs)
		}
		if fetched := f.getJob(t, job.Id); !proto.Equal(fetched, job) {
			t.Fatalf("%s: GetJob = %v, want %v", name, fetched, job)
		}
		listed := f.jobList(t, &jidokav1.ListJobsRequest{}).Jobs
		if i := slices.IndexFunc(listed, func(l *jidokav1.Job) bool { return l.Id == job.Id }); i < 0 || !proto.Equal(listed[i], job) {
			t.Fatalf("%s: ListJobs = %v, want %v", name, listed, job)
		}
		if stored, err := f.store.Job(t.Context(), job.Id); err != nil || stored.Harness != "codex" || stored.Model != "gpt-5-codex" {
			t.Fatalf("%s: stored job = %+v, err = %v", name, stored, err)
		}
	}
}

// ListJobs filters by the states a job is shown in. A job a runner has not taken
// is QUEUED and one it is running is RUNNING, though the store calls both working.
func TestListJobsFiltersByStateAndSorts(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	base := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	tick := 0
	f.store.SetClock(func() time.Time {
		tick++
		return base.Add(time.Duration(tick) * time.Minute)
	})

	queued := f.run(t, "queued")
	running := f.run(t, "running")
	failed := f.run(t, "failed")
	waiting := f.run(t, "waiting")
	prReady := f.run(t, "pr-ready")
	done := f.run(t, "done")
	cancelled := f.run(t, "cancelled")
	// A run for the "running" job only.
	if _, err := f.store.QueueRun(t.Context(), running.Id, runnerv1.StepsHarness, nil, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.server.engine.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}}); err != nil {
		t.Fatal(err)
	}
	apply := func(id string, event jobs.Event) {
		t.Helper()
		if _, _, err := f.store.Apply(t.Context(), id, event); err != nil {
			t.Fatal(err)
		}
	}
	apply(failed.Id, jobs.CannotRun{})
	apply(waiting.Id, pausedAt("approve", "Go?"))
	apply(prReady.Id, prOpened(3, "", nil))
	apply(done.Id, noChange(""))
	if _, err := f.store.Cancel(t.Context(), cancelled.Id, "alice"); err != nil {
		t.Fatal(err)
	}

	ids := func(request *jidokav1.ListJobsRequest) []string {
		t.Helper()
		var found []string
		for _, job := range f.jobList(t, request).Jobs {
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

	// The states of the jobs listed are the states they are filtered by, and the counts cover them all.
	list := f.jobList(t, &jidokav1.ListJobsRequest{})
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

	// By default the job created last comes first. Sorting by update puts the job that changed last first.
	if first := list.Jobs[0].Id; first != cancelled.Id {
		t.Errorf("newest first = %s, want %s", first, cancelled.Id)
	}
	if _, err := f.store.Reply(t.Context(), done.Id, "alice", "", []jobs.Comment{{Body: "One more thing."}}); err != nil {
		t.Fatal(err)
	}
	byCreated := f.jobList(t, &jidokav1.ListJobsRequest{Sort: jidokav1.JobSort_JOB_SORT_CREATED}).Jobs
	byUpdated := f.jobList(t, &jidokav1.ListJobsRequest{Sort: jidokav1.JobSort_JOB_SORT_UPDATED}).Jobs
	if byCreated[0].Id != cancelled.Id || byUpdated[0].Id != done.Id {
		t.Errorf("by created first = %s, by updated first = %s; want %s and %s", byCreated[0].Id, byUpdated[0].Id, cancelled.Id, done.Id)
	}
}

// The board keeps every job that has not ended, and only done_limit of the rest.
func TestListJobsBoardShowsActiveJobsAndTheLatestFinishedOnes(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	active := f.run(t, "active")
	var finished []string
	for i := range 5 {
		job := f.run(t, "finished-"+string(rune('a'+i)))
		if _, _, err := f.store.Apply(t.Context(), job.Id, noChange("")); err != nil {
			t.Fatal(err)
		}
		finished = append(finished, job.Id)
	}
	board := f.jobList(t, &jidokav1.ListJobsRequest{View: jidokav1.JobListView_JOB_LIST_VIEW_BOARD, DoneLimit: 2})
	if len(board.Jobs) != 3 || board.Jobs[0].Id != active.Id || board.Total != 6 || board.GetDoneTotal() != 5 || board.GetDoneLimit() != 2 || !board.HasMore {
		t.Fatalf("board = %v", board)
	}
	for _, job := range board.Jobs[1:] {
		if job.State != jidokav1.JobState_JOB_STATE_DONE || !slices.Contains(finished, job.Id) {
			t.Fatalf("board job = %v", job)
		}
	}
	// With room for every finished job, nothing more follows.
	if all := f.jobList(t, &jidokav1.ListJobsRequest{View: jidokav1.JobListView_JOB_LIST_VIEW_BOARD, DoneLimit: 5}); len(all.Jobs) != 6 || all.HasMore {
		t.Fatalf("board = %v", all)
	}
}

// GetJob is everything the job page shows, in one answer.
func TestGetJobReturnsTheWholeJobPage(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	loaded := &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"default": {Name: "default", Steps: []runnerv1.Step{{Name: "checkout", Run: "true"}, {Name: "work", Run: "true"}, {Name: "publish", Run: "true"}}},
		},
		Files: map[string]string{},
	}
	f.server.factory, f.server.engine.Factory = loaded, loaded
	f.server.intake.Update("default", []string{"owner/repo"}, loaded.Pipeline)
	created := f.run(t, "page")
	advance(t, f.server.engine, created.Id)

	// Waiting for a run: the pipeline's steps and nothing keeping the job from a runner yet.
	queued := f.jobDetail(t, created.Id)
	if len(queued.Steps) != 3 || queued.Steps[1].Name != "work" || len(queued.Runs) != 1 || queued.Runs[0].State != jidokav1.RunState_RUN_STATE_QUEUED || queued.Runs[0].Runner != "" {
		t.Fatalf("queued = %v", queued)
	}

	run := f.mustNextRun(t, f.token, stepsHello)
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
			{Name: "work", Kind: "step", State: "succeeded", DurationMillis: 4000, Tokens: &tokens, Cost: &cost, Agents: []runnerv1.Agent{{Name: "coder", Harness: "codex", Model: "gpt-5-codex"}}},
			{Name: "publish", Kind: "step", State: "failed", DurationMillis: 500, Error: "rejected"},
		},
	}
	f.mustComplete(t, f.token, run.RunID, completion)

	detail := f.jobDetail(t, created.Id)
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
	if work := got.Steps[1]; work.GetTokens() != 900 || work.GetCostUsd() != 0.25 || len(work.Agents) != 1 || work.Agents[0].Name != "coder" || work.Agents[0].Harness != "codex" || work.Agents[0].Model != "gpt-5-codex" {
		t.Fatalf("work step = %v", work)
	}
	if detail.Figures.Tokens != 900 || detail.Figures.GetCostUsd() != 0.25 || detail.Figures.Elapsed == nil {
		t.Fatalf("figures = %v", detail.Figures)
	}
	if detail.Wait != nil || len(detail.Children) != 0 {
		t.Fatalf("detail = %v", detail)
	}

	// A rerun queues the job again, and the next run it gets is queued after the first.
	rerun, err := f.rerunJob(t, created.Id, "", f.token)
	if err != nil || rerun.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("rerun = %v, err = %v", rerun, err)
	}
	advance(t, f.server.engine, created.Id)
	if again := f.jobDetail(t, created.Id); len(again.Runs) != 2 || again.Runs[1].State != jidokav1.RunState_RUN_STATE_QUEUED {
		t.Fatalf("runs = %v", again.Runs)
	}
	if _, err := f.getJobAs(t, "j_missing", f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("a missing job: err = %v", err)
	}
}

// The events of a run are read a page at a time with the cursor each page gives.
// The bytes a process printed come back as bytes, not as the text a runner
// sent them as.
func TestListRunEventsPagesWithTheCursorAndDecodesData(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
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
		f.ingest(t, run.RunID, batch...)
	}

	first, err := f.listRunEvents(t, run.RunID, 0, f.token)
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

	second, err := f.listRunEvents(t, run.RunID, first.NextCursor, f.token)
	if err != nil || len(second.Events) != 2 || second.Events[0].Sequence != 129 || second.NextCursor != 130 {
		t.Fatalf("second page = %v, err = %v", second, err)
	}
	// A page past the last event is empty and keeps the cursor.
	last, err := f.listRunEvents(t, run.RunID, second.NextCursor, f.token)
	if err != nil || len(last.Events) != 0 || last.NextCursor != 130 {
		t.Fatalf("last page = %v, err = %v", last, err)
	}
	if _, err := f.listRunEvents(t, run.RunID, -1, f.token); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("negative cursor: err = %v", err)
	}
	if _, err := f.listRunEvents(t, "run_missing", 0, f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing run: err = %v", err)
	}
}
