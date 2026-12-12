package controlplane

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/triggers"
)

func (f *fixture) connect(t *testing.T) {
	t.Helper()
	f.server.intake.Repositories = []string{"owner/repo"}
}

func TestCreateJobReportsWhetherItCreatedTheJob(t *testing.T) {
	f := newFixture(t)
	first := f.assign(t, "r1")
	if first.CreatedBy != "runner-1" || first.State != jobs.Working || first.Title != "T" {
		t.Fatalf("job = %+v", first)
	}
	request := promptJob("r1")
	request.Title = "T"
	again, err := f.createJob(t, f.token, request)
	if err != nil || again.Created || again.Job.Id != first.ID {
		t.Fatalf("repeat = %v, err = %v", again, err)
	}
}

func TestCreateJobWithARepositoryThatIsNotConnected(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	request := promptJob("r1")
	request.Repository = "elsewhere/repo"
	_, err := f.createJob(t, f.token, request)
	if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("err = %v", err)
	}
}

func TestListJobsFiltersNewestFirst(t *testing.T) {
	f := newFixture(t)
	first := f.assign(t, "r1")
	time.Sleep(2 * time.Millisecond)
	second := f.assign(t, "r2")
	if _, _, err := f.store.Apply(t.Context(), second.ID, jobs.CannotRun{}); err != nil {
		t.Fatal(err)
	}
	list := func(request *jidokav1.ListJobsRequest) []*jidokav1.Job {
		t.Helper()
		return f.jobList(t, request).Jobs
	}
	if all := list(&jidokav1.ListJobsRequest{}); len(all) != 2 || all[0].Id != second.ID || all[1].Id != first.ID {
		t.Fatalf("all = %v", all)
	}
	if failed := list(&jidokav1.ListJobsRequest{States: []jidokav1.JobState{jidokav1.JobState_JOB_STATE_FAILED}, Repository: "owner/repo"}); len(failed) != 1 || failed[0].Id != second.ID {
		t.Fatalf("failed = %v", failed)
	}
	if none := list(&jidokav1.ListJobsRequest{Repository: "other/repo"}); len(none) != 0 {
		t.Fatalf("none = %v", none)
	}
}

func TestListJobsPaginationAndBoardView(t *testing.T) {
	f := newFixture(t)
	f.connect(t)

	start := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	tick := 0
	f.store.SetClock(func() time.Time {
		tick++
		return start.Add(time.Duration(tick) * time.Second)
	})

	// Create 3 active jobs first, then 207 finished jobs (210 total, past the old 200 cliff).
	activeIDs := map[string]bool{}
	for i := range 3 {
		created, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{
			Source: "api", Origin: "api", Repo: "owner/repo", Title: fmt.Sprintf("Active %d", i), Body: "Do it", Agent: "default", CreatedBy: "alice", SourceKey: fmt.Sprintf("api:a:%d", i),
		})
		if err != nil {
			t.Fatal(err)
		}
		activeIDs[created.ID] = true
	}
	for i := range 207 {
		created, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{
			Source: "api", Origin: "api", Repo: "owner/repo", Title: fmt.Sprintf("Done %d", i), Body: "Do it", Agent: "default", CreatedBy: "alice", SourceKey: fmt.Sprintf("api:d:%d", i),
		})
		if err != nil {
			t.Fatal(err)
		}
		var event jobs.Event = noChange("")
		if i%2 == 1 {
			event = jobs.CannotRun{}
		}
		if _, _, err := f.store.Apply(t.Context(), created.ID, event); err != nil {
			t.Fatal(err)
		}
	}

	// A request with no limit keeps the 200-job default while reporting total and has_more.
	def := f.jobList(t, &jidokav1.ListJobsRequest{})
	if len(def.Jobs) != 200 || def.Total != 210 || def.Limit != 200 || def.Offset != 0 || !def.HasMore {
		t.Fatalf("default = len=%d total=%d limit=%d offset=%d has_more=%v", len(def.Jobs), def.Total, def.Limit, def.Offset, def.HasMore)
	}
	if counts := def.Counts; counts.Queued != 3 || counts.Done != 104 || counts.Failed != 103 || counts.Running != 0 {
		t.Fatalf("counts = %v", counts)
	}
	if !slices.Contains(def.Sources, "api") {
		t.Fatalf("sources = %v", def.Sources)
	}

	// Paginating with limit 50 reaches items 201..210 cleanly.
	page5 := f.jobList(t, &jidokav1.ListJobsRequest{Limit: 50, Offset: 200})
	if len(page5.Jobs) != 10 || page5.Total != 210 || page5.Limit != 50 || page5.Offset != 200 || page5.HasMore {
		t.Fatalf("page5 = len=%d total=%d limit=%d offset=%d has_more=%v", len(page5.Jobs), page5.Total, page5.Limit, page5.Offset, page5.HasMore)
	}
	// Several states filter together.
	doneOnly := f.jobList(t, &jidokav1.ListJobsRequest{States: []jidokav1.JobState{jidokav1.JobState_JOB_STATE_DONE, jidokav1.JobState_JOB_STATE_PR_READY}, Limit: 50})
	if doneOnly.Total != 104 || len(doneOnly.Jobs) != 50 || !doneOnly.HasMore {
		t.Fatalf("doneOnly = len=%d total=%d has_more=%v", len(doneOnly.Jobs), doneOnly.Total, doneOnly.HasMore)
	}

	// The board view returns all 3 active jobs (even though older than 200 finished jobs)
	// plus exactly 20 finished jobs, with done_total 207 and has_more.
	board := f.jobList(t, &jidokav1.ListJobsRequest{View: jidokav1.JobListView_JOB_LIST_VIEW_BOARD})
	if board.DoneTotal == nil || *board.DoneTotal != 207 || board.DoneLimit == nil || *board.DoneLimit != 20 || !board.HasMore {
		t.Fatalf("board = done_total=%v done_limit=%v has_more=%v", board.DoneTotal, board.DoneLimit, board.HasMore)
	}
	if len(board.Jobs) != 23 || board.Total != 210 {
		t.Fatalf("board len=%d total=%d, want 23 and 210", len(board.Jobs), board.Total)
	}
	seenActive := 0
	for _, job := range board.Jobs {
		if activeIDs[job.Id] {
			seenActive++
		}
	}
	if seenActive != 3 {
		t.Fatalf("board active = %d, want 3", seenActive)
	}
	// The list view sets neither done_total nor done_limit.
	if def.DoneTotal != nil || def.DoneLimit != nil {
		t.Fatalf("list = done_total=%v done_limit=%v", def.DoneTotal, def.DoneLimit)
	}

	// An invalid page size, offset or state is INVALID_ARGUMENT.
	for name, request := range map[string]*jidokav1.ListJobsRequest{
		"negative limit":       {Limit: -5},
		"limit over the cap":   {Limit: 201},
		"negative offset":      {Offset: -1},
		"negative done_limit":  {View: jidokav1.JobListView_JOB_LIST_VIEW_BOARD, DoneLimit: -1},
		"done_limit over cap":  {View: jidokav1.JobListView_JOB_LIST_VIEW_BOARD, DoneLimit: 201},
		"unspecified state":    {States: []jidokav1.JobState{jidokav1.JobState_JOB_STATE_UNSPECIFIED}},
		"a state this doesn't": {States: []jidokav1.JobState{99}},
	} {
		if _, err := f.listJobs(t, f.token, request); codeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v, want INVALID_ARGUMENT", name, err)
		}
	}
}

func TestGetJobReturnsHistoryRunsAndFigures(t *testing.T) {
	f := newFixture(t)
	f.queueRun(t)
	listed, err := f.store.ListJobs(t.Context(), jobstore.JobFilter{})
	if err != nil || len(listed) != 1 {
		t.Fatalf("listed = %+v, err = %v", listed, err)
	}
	detail := f.jobDetail(t, listed[0].ID)
	if detail.Job.Id != listed[0].ID || len(detail.History) != 1 || len(detail.Runs) != 1 || detail.Runs[0].Runner != "runner-1" || detail.Figures == nil {
		t.Fatalf("detail = %v", detail)
	}
	if detail.History[0].Kind != jidokav1.HistoryKind_HISTORY_KIND_REQUEST || detail.History[0].Body != "Do it" || detail.Runs[0].State != jidokav1.RunState_RUN_STATE_RUNNING {
		t.Fatalf("detail = %v", detail)
	}
	if _, err := f.getJobAs(t, "j_missing", f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("err = %v", err)
	}
}

func TestCancelConflictsOnceEnded(t *testing.T) {
	f := newFixture(t)
	job := f.assign(t, "r1")
	cancelled, err := f.cancelJob(t, job.ID, f.token)
	if err != nil || cancelled.State != jidokav1.JobState_JOB_STATE_CANCELLED {
		t.Fatalf("cancelled = %v, err = %v", cancelled, err)
	}
	if _, err := f.cancelJob(t, job.ID, f.token); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("second cancel: err = %v", err)
	}
	if _, err := f.cancelJob(t, "j_missing", f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing: err = %v", err)
	}
}

func TestListRunEventsPage(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	f.ingest(t, run.RunID, json.RawMessage(`{"sequence":1,"type":"assistant"}`), json.RawMessage(`{"sequence":2,"type":"assistant"}`))
	page, err := f.listRunEvents(t, run.RunID, 1, f.token)
	if err != nil || page.NextCursor != 2 || len(page.Events) != 1 || page.Events[0].Sequence != 2 || page.Events[0].Type != "assistant" {
		t.Fatalf("page = %v, err = %v", page, err)
	}
	if _, err := f.listRunEvents(t, run.RunID, -1, f.token); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("negative cursor: err = %v", err)
	}
	if _, err := f.listRunEvents(t, "run_missing", 0, f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing run: err = %v", err)
	}
}

// A run that could not push its change sends it as a patch, which the job page
// downloads. A patch is larger than other requests, so its completion is too.
func TestARunsSavedPatchDownloads(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	if _, err := f.getRunPatch(t, run.RunID, f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("before completion: err = %v", err)
	}
	patch := []byte("Subject: [PATCH] Use Postgres\n" + strings.Repeat("+x\n", 1<<20))
	f.mustComplete(t, f.token, run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "step publish: GitHub rejected the push", Patch: patch})
	got, err := f.getRunPatch(t, run.RunID, f.token)
	if err != nil || !bytes.Equal(got.Patch, patch) || got.FileName != run.JobID+".patch" {
		t.Fatalf("patch = %d bytes, file name %q, err = %v", len(got.GetPatch()), got.GetFileName(), err)
	}
	if detail := f.jobDetail(t, run.JobID); !detail.Runs[0].HasPatch {
		t.Fatalf("run = %v", detail.Runs[0])
	}
	if _, err := f.getRunPatch(t, "run_missing", f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing run: err = %v", err)
	}
}

func TestPatchNameKeepsOnlySafeCharacters(t *testing.T) {
	if got := patchName(`j_1"; x=y`); got != "j_1xy.patch" {
		t.Fatalf("name = %q", got)
	}
	if got := patchName(`"`); got != "change.patch" {
		t.Fatalf("name = %q", got)
	}
}

func TestGetLedger(t *testing.T) {
	f := newFixture(t)
	f.assign(t, "r1")
	since := timestamppb.New(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
	ledger := f.getLedger(t, f.token, &jidokav1.GetLedgerRequest{Repository: "owner/repo", Since: since})
	if ledger.MergedPullRequests != 0 {
		t.Fatalf("ledger = %v", ledger)
	}
	if ledger := f.getLedger(t, f.token, &jidokav1.GetLedgerRequest{}); ledger.MergedPullRequests != 0 {
		t.Fatalf("a ledger for all time and every repository = %v", ledger)
	}
	if _, err := f.insightsClient().GetLedger(t.Context(), connect.NewRequest(&jidokav1.GetLedgerRequest{})); codeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("signed out: err = %v", err)
	}
}

func TestGetUsageCoversTheLastTwoWeeks(t *testing.T) {
	f := newFixture(t)
	response, err := f.insightsClient().GetUsage(t.Context(), withToken(connect.NewRequest(&jidokav1.GetUsageRequest{}), f.token))
	if err != nil {
		t.Fatal(err)
	}
	days := response.Msg.Days
	if len(days) != 14 || days[13].Day != time.Now().UTC().Format(time.DateOnly) {
		t.Fatalf("usage = %v", days)
	}
	if _, err := f.insightsClient().GetUsage(t.Context(), connect.NewRequest(&jidokav1.GetUsageRequest{})); codeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("signed out: err = %v", err)
	}
}

func TestAutomationRoutes(t *testing.T) {
	f := newFixture(t)
	if err := f.server.factoryStore.AddProject(t.Context(), "owner/repo", "alice"); err != nil {
		t.Fatal(err)
	}
	cron, err := triggers.ParseCron("0 9 * * *", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	f.server.schedule.Automations = []factory.Automation{{Name: "nightly", Repo: "owner/repo", Pipeline: "default", Prompt: "Do the nightly work", Cron: cron}}
	listed := f.automations(t)
	if len(listed) != 1 || listed[0].NextDue == nil || listed[0].LastJob != nil {
		t.Fatalf("automations = %v", listed)
	}
	if got := listed[0]; got.Name != "nightly" || got.Spec.Repository != "owner/repo" || got.Spec.Pipeline != "default" || got.Spec.Schedule != "0 9 * * *" || got.Spec.Timezone != "UTC" || got.Spec.Prompt != "Do the nightly work" {
		t.Fatalf("automation = %v", got)
	}

	first, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "nightly"})
	if err != nil || !first.Created {
		t.Fatalf("run: created = %v, err = %v", first.GetCreated(), err)
	}
	if first.Job.Source != "schedule" || first.Job.CreatedBy != "runner-1" {
		t.Fatalf("job = %v", first.Job)
	}
	entries, err := f.store.Entries(t.Context(), first.Job.Id)
	if err != nil || len(entries) != 1 || entries[0].Body != "Do the nightly work" {
		t.Fatalf("entries = %+v, err = %v", entries, err)
	}
	again, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "nightly"})
	if err != nil || again.Created || again.Job.Id != first.Job.Id {
		t.Fatalf("second run = %v, err = %v", again, err)
	}
	if _, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "missing"}); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing automation: err = %v", err)
	}
	if _, _, err := f.store.Apply(t.Context(), first.Job.Id, noChange("Checked 3 PRs")); err != nil {
		t.Fatal(err)
	}
	listed = f.automations(t)
	if len(listed) != 1 || listed[0].LastJob == nil || listed[0].LastJob.Job.Id != first.Job.Id || listed[0].LastJob.Job.State != jidokav1.JobState_JOB_STATE_DONE || listed[0].LastJob.Outcome != "Checked 3 PRs" {
		t.Fatalf("automations = %v", listed)
	}

	// An edited prompt overrides this run only without changing the saved prompt.
	prompt := "  Focus only on flaky tests  "
	edited, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "nightly", Prompt: &prompt})
	if err != nil || !edited.Created {
		t.Fatalf("edited run: created = %v, err = %v", edited.GetCreated(), err)
	}
	if edited.Job.Id == first.Job.Id {
		t.Fatalf("expected a new job, got %s", edited.Job.Id)
	}
	entries, err = f.store.Entries(t.Context(), edited.Job.Id)
	if err != nil || len(entries) != 1 || entries[0].Body != "Focus only on flaky tests" {
		t.Fatalf("edited entries = %+v, err = %v", entries, err)
	}
	if listed := f.automations(t); listed[0].Spec.Prompt != "Do the nightly work" {
		t.Fatalf("saved prompt changed to %q", listed[0].Spec.Prompt)
	}

	// End the edited run, then confirm a run with no overrides falls back to the saved prompt.
	if _, err := f.store.Cancel(t.Context(), edited.Job.Id, "test"); err != nil {
		t.Fatal(err)
	}
	fallback, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "nightly"})
	if err != nil || !fallback.Created {
		t.Fatalf("no-override run: created = %v, err = %v", fallback.GetCreated(), err)
	}
	entries, err = f.store.Entries(t.Context(), fallback.Job.Id)
	if err != nil || len(entries) != 1 || entries[0].Body != "Do the nightly work" {
		t.Fatalf("fallback entries = %+v, err = %v", entries, err)
	}

	// A blank prompt override is not a prompt.
	blank := "   "
	if _, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "nightly", Prompt: &blank}); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("blank prompt: err = %v", err)
	}
}

func TestAutomationCRUDAndRunOverrides(t *testing.T) {
	f := newFixture(t)
	if err := f.server.factoryStore.AddProject(t.Context(), "owner/repo", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := f.server.factoryStore.AddProject(t.Context(), "owner/other", "alice"); err != nil {
		t.Fatal(err)
	}
	cron, err := triggers.ParseCron("0 9 * * *", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	f.server.schedule.Automations = []factory.Automation{{Name: "from-file", Repo: "owner/repo", Pipeline: "default", Prompt: "File prompt", Cron: cron}}

	// Reject colliding with a file automation or invalid inputs.
	if _, err := f.createAutomation(t, "from-file", automationSpec("Clash")); codeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("file clash: err = %v", err)
	}
	badTimezone := automationSpec("Go")
	badTimezone.Timezone = "UTC"
	if _, err := f.createAutomation(t, "bad-tz", badTimezone); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("timezone without schedule: err = %v", err)
	}
	badHarness := automationSpec("Go")
	badHarness.Harness = "unknown"
	if _, err := f.createAutomation(t, "bad-harness", badHarness); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("bad harness: err = %v", err)
	}

	// Create a manual-only automation with harness and model.
	audit := automationSpec("Audit the repo.")
	audit.Harness, audit.Model = "codex", "gpt-5-codex"
	created, err := f.createAutomation(t, "codex-audit", audit)
	if err != nil {
		t.Fatal(err)
	}
	if created.Name != "codex-audit" || !created.Editable || created.Spec.Model != "gpt-5-codex" {
		t.Fatalf("created = %v", created)
	}
	if _, err := f.createAutomation(t, "codex-audit", audit); codeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("saved clash: err = %v", err)
	}

	// List returns both file (editable=false) and UI (editable=true, no next_due).
	listed := f.automations(t)
	if len(listed) != 2 {
		t.Fatalf("automations = %v", listed)
	}
	uiItem, fileItem := listed[0], listed[1]
	if uiItem.Name != "codex-audit" || !uiItem.Editable || uiItem.NextDue != nil || uiItem.Spec.Harness != "codex" || uiItem.Spec.Model != "gpt-5-codex" {
		t.Fatalf("uiItem = %v", uiItem)
	}
	if fileItem.Name != "from-file" || fileItem.Editable || fileItem.NextDue == nil {
		t.Fatalf("fileItem = %v", fileItem)
	}

	// Update UI automation (omitting timezone defaults cleanly to UTC); reject editing or deleting file automation.
	next := automationSpec("Updated audit prompt.")
	next.Repository, next.Harness, next.Model, next.Schedule = "owner/other", "claude", "opus", "0 8 * * 1-5"
	updated, err := f.updateAutomation(t, "codex-audit", next)
	if err != nil || updated.Spec.Timezone != "UTC" || updated.Spec.Repository != "owner/other" {
		t.Fatalf("update = %v, err = %v", updated, err)
	}
	if _, err := f.updateAutomation(t, "from-file", automationSpec("No")); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("edit file: err = %v", err)
	}
	if err := f.deleteAutomation(t, "from-file"); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("delete file: err = %v", err)
	}
	if _, err := f.updateAutomation(t, "missing", automationSpec("No")); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("update missing: err = %v", err)
	}

	// Run with per-run overrides and verify the job reflects them.
	repository, harness, model, prompt := "owner/repo", "codex", "gpt-5.3-codex", "One-off Codex run."
	started, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "codex-audit", Repository: &repository, Harness: &harness, Model: &model, Prompt: &prompt})
	if err != nil || !started.Created {
		t.Fatalf("run override: created = %v, err = %v", started.GetCreated(), err)
	}
	if got := started.Job; got.Repository != "owner/repo" || got.Harness != "codex" || got.Model != "gpt-5.3-codex" {
		t.Fatalf("started = %v", got)
	}
	if _, err := f.store.Cancel(t.Context(), started.Job.Id, "test"); err != nil {
		t.Fatal(err)
	}

	// Disconnecting the automation's saved project blocks running it until updated or reconnected.
	if removed, err := f.server.factoryStore.RemoveProject(t.Context(), "owner/other"); err != nil || !removed {
		t.Fatalf("remove project = %v, %v", removed, err)
	}
	if _, err := f.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "codex-audit"}); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("run disconnected: err = %v", err)
	}

	// Delete UI automation.
	if err := f.deleteAutomation(t, "codex-audit"); err != nil {
		t.Fatal(err)
	}
	if err := f.deleteAutomation(t, "codex-audit"); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("second delete: err = %v", err)
	}
}

func TestRerunJobAndPipelineSteps(t *testing.T) {
	f := newFixture(t)
	job := f.assign(t, "r1")
	detail := f.jobDetail(t, job.ID)
	if len(detail.Steps) != 1 || detail.Steps[0].Name != "work" {
		t.Fatalf("steps = %v", detail.Steps)
	}
	if _, err := f.rerunJob(t, job.ID, "", f.token); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("working: err = %v", err)
	}
	if _, _, err := f.store.Apply(t.Context(), job.ID, jobs.CannotRun{}); err != nil {
		t.Fatal(err)
	}
	rerun, err := f.rerunJob(t, job.ID, "", f.token)
	if err != nil || rerun.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("rerun = %v, err = %v", rerun, err)
	}
	if _, err := f.rerunJob(t, job.ID, "", ""); codeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("no token: err = %v", err)
	}
	if _, err := f.rerunJob(t, "j_missing", "", f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing: err = %v", err)
	}
}

func TestGetStats(t *testing.T) {
	f := newFixture(t)
	f.assign(t, "r1")
	stats := f.getStats(t, &jidokav1.GetStatsRequest{Days: 7})
	if stats.Days != 7 || len(stats.Daily) != 7 || stats.Jobs.Total != 1 || stats.Jobs.Active != 1 || len(stats.ByRepository) != 1 {
		t.Fatalf("stats = %v", stats)
	}
	// The dashboard reads these even when nothing has merged yet.
	if stats.Cycle == nil || stats.Touches == nil || stats.Steward == nil || stats.PullRequests == nil || stats.MergeGate == nil || stats.MonthSpend == nil || stats.RunTime == nil || stats.WaitTime == nil {
		t.Fatalf("stats lack a section: %v", stats)
	}
	if stats.PullRequests.Opened != 0 || stats.MergeGate.Evaluated != 0 || len(stats.Steps) != 0 || len(stats.Models) != 0 || len(stats.ModelSteps) != 0 || !slices.Equal(stats.Repositories, []string{"owner/repo"}) {
		t.Fatalf("stats = %v", stats)
	}
	// A request with no range asks for the default two weeks.
	if stats := f.getStats(t, &jidokav1.GetStatsRequest{}); stats.Days != 14 || len(stats.Daily) != 14 {
		t.Fatalf("default range: days = %d, daily = %d", stats.Days, len(stats.Daily))
	}
	for _, days := range []int32{-1, 91} {
		_, err := f.insightsClient().GetStats(t.Context(), withToken(connect.NewRequest(&jidokav1.GetStatsRequest{Days: days}), f.token))
		if codeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("days = %d: err = %v, want invalid_argument", days, err)
		}
	}
	if _, err := f.insightsClient().GetStats(t.Context(), connect.NewRequest(&jidokav1.GetStatsRequest{})); codeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("signed out: err = %v", err)
	}
}

func TestGetStatsFiltersByRepositoryAndReportsModelsAndSpend(t *testing.T) {
	f := newFixture(t)
	f.server.intake.Repositories = []string{"owner/app", "owner/api"}
	ctx := t.Context()

	assignRepo := func(id, repo string) jobstore.Job {
		t.Helper()
		request := promptJob(id)
		request.Repository, request.Title = repo, "T "+id
		request.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "Do it"}
		created, err := f.createJob(t, f.token, request)
		if err != nil {
			t.Fatal(err)
		}
		job, err := f.store.Job(ctx, created.Job.Id)
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	complete := func(job jobstore.Job, merged bool, gate *jobs.MergeGate, stages ...runnerv1.StageResult) {
		t.Helper()
		if _, err := f.store.QueueRun(ctx, job.ID, runnerv1.StepsHarness, nil, 0); err != nil {
			t.Fatal(err)
		}
		claim, err := f.store.ClaimRun(ctx, "runner-1", []string{runnerv1.StepsHarness}, time.Now().Add(time.Hour), func(_ runstore.Run, cand jobstore.Job) bool { return cand.ID == job.ID }, nil)
		if err != nil || claim == nil {
			t.Fatalf("claim = %v, err = %v", claim, err)
		}
		tokens, cost := runnerv1.Totals(stages)
		now := time.Now().UTC()
		ended := prOpened(1, "", gate)
		ended.PR.OpenedAt = now
		if merged {
			ended.Report.Outcome = runnerv1.OutcomeNoChange
			ended.PR.Merged, ended.PR.ChangedAt = true, now
		}
		if _, _, err := f.store.CompleteRun(ctx, runstore.Completion{RunID: claim.Run.ID, Status: runs.Succeeded, Tokens: tokens, Cost: cost, Stages: stages}, ended, nil, nil); err != nil {
			t.Fatal(err)
		}
	}

	appJob := assignRepo("r-app", "owner/app")
	apiJob := assignRepo("r-api", "owner/api")
	tok1, cost1 := int64(10_000), 1.25
	tok2 := int64(25_000)
	complete(appJob, true, &jobs.MergeGate{Decision: "approve", Risk: "low", Reason: "Small test-backed fix."},
		runnerv1.StageResult{Name: "implement", State: string(runs.Succeeded), DurationMillis: 40_000, Tokens: &tok1, Cost: &cost1, Agents: []runnerv1.Agent{{Name: "coder", Harness: "claude", Model: "claude-opus-5-5"}}},
		runnerv1.StageResult{Name: "review", State: string(runs.Succeeded), DurationMillis: 20_000, Tokens: &tok2, CostUnknown: true, Agents: []runnerv1.Agent{{Name: "review", Harness: "agy", Model: "gemini-4-neon-high"}}})
	tok3, cost3 := int64(5_000), 0.50
	complete(apiJob, false, &jobs.MergeGate{Decision: "human_review", Risk: "high", Reason: "Tripwire: touches auth middleware."},
		runnerv1.StageResult{Name: "implement", State: string(runs.Succeeded), DurationMillis: 15_000, Tokens: &tok3, Cost: &cost3, Agents: []runnerv1.Agent{{Name: "coder", Harness: "claude", Model: "claude-opus-5-5"}}})

	spend := func(stats *jidokav1.GetStatsResponse) float64 { return stats.MonthSpend.CostUsd }
	perMergedPR := func(stats *jidokav1.GetStatsResponse) float64 {
		if stats.CostPerMergedPr == nil {
			return -1
		}
		return *stats.CostPerMergedPr
	}

	all := f.getStats(t, &jidokav1.GetStatsRequest{Days: 7})
	if all.Jobs.Total != 2 || len(all.Repositories) != 2 || len(all.Models) != 2 || len(all.ModelSteps) != 2 || all.CostUsd != 1.75 || all.CostUnknown != 1 || spend(all) != 1.75 || perMergedPR(all) != 1.75 {
		t.Fatalf("all = %v", all)
	}
	if want := (&jidokav1.MergeGateTotals{Evaluated: 2, Approved: 1, AutoMerged: 1, HeldTripwire: 1, LowRisk: 1, HighRisk: 1}); !proto.Equal(all.MergeGate, want) {
		t.Fatalf("all merge_gate = %v", all.MergeGate)
	}

	app := f.getStats(t, &jidokav1.GetStatsRequest{Days: 7, Repository: "owner/app"})
	if app.Repository != "owner/app" || len(app.Repositories) != 2 || app.Jobs.Total != 1 || app.CostUsd != 1.25 || app.CostUnknown != 1 || spend(app) != 1.25 || perMergedPR(app) != 1.25 || len(app.Models) != 2 {
		t.Fatalf("app = %v", app)
	}
	if want := (&jidokav1.MergeGateTotals{Evaluated: 1, Approved: 1, AutoMerged: 1, LowRisk: 1}); !proto.Equal(app.MergeGate, want) {
		t.Fatalf("app merge_gate = %v", app.MergeGate)
	}

	api := f.getStats(t, &jidokav1.GetStatsRequest{Days: 7, Repository: "owner/api"})
	if api.Repository != "owner/api" || api.Jobs.Total != 1 || api.CostUsd != 0.50 || api.CostUnknown != 0 || api.CostPerMergedPr != nil || len(api.Models) != 1 || api.Models[0].Harness != "claude" {
		t.Fatalf("api = %v", api)
	}
	if want := (&jidokav1.MergeGateTotals{Evaluated: 1, HeldTripwire: 1, HighRisk: 1}); !proto.Equal(api.MergeGate, want) {
		t.Fatalf("api merge_gate = %v", api.MergeGate)
	}
}

func TestListPipelinesListsEachPipelinesSteps(t *testing.T) {
	f := newFixture(t)
	f.server.factory = &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"spec":    {Name: "spec", Description: "Write a spec.", Steps: []runnerv1.Step{{Name: "checkout", Run: "checkout.sh"}, {Name: "write", Run: "jidoka agent writer"}}},
			"default": {Name: "default", Description: "Do the work.", Steps: []runnerv1.Step{{Name: "work", Run: "review.sh"}}},
		},
		Agents: map[string]harness.Agent{
			"writer": {Name: "writer", Harness: "claude"},
			"review": {Name: "review", Harness: "agy", Model: "gemini-4-neon-high"},
			"revise": {Name: "revise", Harness: "codex"},
		},
		Files: map[string]string{"scripts/review.sh": "#!/bin/sh\njidoka agent review\njidoka   agent revise\njidoka agent ghost\n"},
	}
	// Each step names its command, referenced scripts, and the agents it runs.
	want := []*jidokav1.Pipeline{
		{Name: "default", Description: "Do the work.", Steps: []*jidokav1.StepDefinition{{
			Name:    "work",
			Run:     "review.sh",
			Scripts: []*jidokav1.StepScript{{Path: "scripts/review.sh", Content: "#!/bin/sh\njidoka agent review\njidoka   agent revise\njidoka agent ghost\n"}},
			Agents:  []*jidokav1.AgentRef{{Name: "review", Harness: "agy", Model: "gemini-4-neon-high"}, {Name: "revise", Harness: "codex"}},
		}}},
		{Name: "spec", Description: "Write a spec.", Steps: []*jidokav1.StepDefinition{
			{Name: "checkout", Run: "checkout.sh", Agents: []*jidokav1.AgentRef{}},
			{Name: "write", Run: "jidoka agent writer", Agents: []*jidokav1.AgentRef{{Name: "writer", Harness: "claude"}}},
		}},
	}
	listed := f.pipelines(t)
	if listed.DefaultPipeline != "default" {
		t.Fatalf("default pipeline = %q", listed.DefaultPipeline)
	}
	requireProtos(t, want, listed.Pipelines)
	if _, err := f.pipelineClient().ListPipelines(t.Context(), connect.NewRequest(&jidokav1.ListPipelinesRequest{})); codeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("signed out: err = %v", err)
	}
}

func TestListPipelinesResolvesExtendsAndHarnessModelOverrides(t *testing.T) {
	f := newFixture(t)
	f.server.factory = &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"default": {
				Name:        "default",
				Description: "Default pipeline.",
				Timeout:     60 * time.Minute,
				Steps: []runnerv1.Step{
					{Name: "checkout", Run: "checkout.sh", TimeoutMillis: (5 * time.Minute).Milliseconds()},
					{Name: "implement", Run: "jidoka agent implement"},
					{Name: "review", Run: "review.sh"},
				},
			},
			"neon": {
				Name:        "neon",
				Description: "Default pipeline on Antigravity (Gemini 4 Neon).",
				Extends:     "default",
				Timeout:     60 * time.Minute,
				Harness:     "agy",
				Model:       "gemini-4-neon-high",
				Steps: []runnerv1.Step{
					{Name: "checkout", Run: "checkout.sh", TimeoutMillis: (5 * time.Minute).Milliseconds(), Harness: "agy", Model: "gemini-4-neon-high"},
					{Name: "implement", Run: "jidoka agent implement", Harness: "agy", Model: "gemini-4-neon-high"},
					{Name: "review", Run: "review.sh", Harness: "claude", Model: "opus"},
				},
			},
		},
		Agents: map[string]harness.Agent{
			"implement": {Name: "implement", Harness: "claude"},
			"review":    {Name: "review", Harness: "claude", Model: "sonnet"},
		},
		Files: map[string]string{
			"scripts/review.sh": "#!/bin/sh\njidoka agent review\n",
		},
	}
	script := []*jidokav1.StepScript{{Path: "scripts/review.sh", Content: "#!/bin/sh\njidoka agent review\n"}}
	hour, checkout := durationpb.New(time.Hour), durationpb.New(5*time.Minute)
	want := []*jidokav1.Pipeline{
		{Name: "default", Description: "Default pipeline.", Timeout: hour, Steps: []*jidokav1.StepDefinition{
			{Name: "checkout", Run: "checkout.sh", Timeout: checkout, Agents: []*jidokav1.AgentRef{}},
			{Name: "implement", Run: "jidoka agent implement", Agents: []*jidokav1.AgentRef{{Name: "implement", Harness: "claude"}}},
			{Name: "review", Run: "review.sh", Scripts: script, Agents: []*jidokav1.AgentRef{{Name: "review", Harness: "claude", Model: "sonnet"}}},
		}},
		{Name: "neon", Description: "Default pipeline on Antigravity (Gemini 4 Neon).", Extends: "default", Harness: "agy", Model: "gemini-4-neon-high", Timeout: hour, Steps: []*jidokav1.StepDefinition{
			{Name: "checkout", Run: "checkout.sh", Timeout: checkout, Agents: []*jidokav1.AgentRef{}},
			{Name: "implement", Run: "jidoka agent implement", Agents: []*jidokav1.AgentRef{{Name: "implement", Harness: "agy", Model: "gemini-4-neon-high"}}},
			{Name: "review", Run: "review.sh", Scripts: script, Agents: []*jidokav1.AgentRef{{Name: "review", Harness: "claude", Model: "opus"}}},
		}},
	}
	requireProtos(t, want, f.pipelines(t).Pipelines)
}

// ENG-132: Run again straight after Cancel must not revive the cancelled run.
func TestRerunConflictsUntilTheCancelledRunStops(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	if _, err := f.cancelJob(t, run.JobID, f.token); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := f.rerunJob(t, run.JobID, "", f.token); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("rerun while the run is still going: err = %v", err)
	}
	if !f.heartbeat(t, f.token, run.RunID) {
		t.Fatal("the heartbeat of a cancelled run was not answered with a cancel")
	}
	f.mustComplete(t, f.token, run.RunID, runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: "no_change", Summary: "Old result"}})
	rerun, err := f.rerunJob(t, run.JobID, "", f.token)
	if err != nil || rerun.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("rerun = %v, err = %v", rerun, err)
	}
	if report, err := f.store.LastReport(t.Context(), run.JobID); err != nil || report != "" {
		t.Fatalf("the cancelled run's report landed: %q, %v", report, err)
	}
}

// A reply never stops a run. A running job keeps the caller's note for its next
// run and runs again when its run ends, instead of ending; a job that ended runs
// again at once.
func TestReplyJobWaitsForTheRunThatIsGoing(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	for name, message := range map[string]string{"empty": " \n", "too long": strings.Repeat("x", maxReplyBytes+1)} {
		if _, err := f.replyJob(t, run.JobID, message, f.token); codeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("%s message: err = %v", name, err)
		}
	}
	if _, err := f.replyJob(t, "j_missing", "Hello", f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing job: err = %v", err)
	}

	replied, err := f.replyJob(t, run.JobID, " Keep the old name as an alias.\n", f.token)
	if err != nil || replied.State != jidokav1.JobState_JOB_STATE_RUNNING {
		t.Fatalf("reply to a running job = %v, err = %v", replied, err)
	}
	if f.heartbeat(t, f.token, run.RunID) {
		t.Fatal("the reply stopped the run that is going")
	}
	history := f.jobDetail(t, run.JobID).History
	note := history[len(history)-1]
	if note.Kind != jidokav1.HistoryKind_HISTORY_KIND_COMMENT || note.Author != "runner-1" || note.Body != "Keep the old name as an alias." || note.ConsumedByRun != "" {
		t.Fatalf("history ends with %+v, want the caller's note, unread", note)
	}

	f.mustComplete(t, f.token, run.RunID, runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: "no_change", Summary: "Nothing to do."}})
	if got := f.getJob(t, run.JobID); got.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("after the run ended: state = %v, want queued to run again", got.State)
	}
	advance(t, f.server.engine, run.JobID)
	next := f.mustNextRun(t, f.token, stepsHello)
	if !strings.Contains(next.Prompt, "Keep the old name as an alias.") {
		t.Fatalf("next run's prompt %q does not carry the reply", next.Prompt)
	}
	history = f.jobDetail(t, run.JobID).History
	if read := history[slices.IndexFunc(history, func(entry *jidokav1.HistoryEntry) bool { return entry.Body == note.Body })]; read.ConsumedByRun != next.RunID {
		t.Fatalf("reply = %+v, want it read by run %s", read, next.RunID)
	}

	f.mustComplete(t, f.token, next.RunID, runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done."}})
	if got := f.getJob(t, run.JobID); got.State != jidokav1.JobState_JOB_STATE_DONE {
		t.Fatalf("after the run that read the reply: state = %v, want done", got.State)
	}
	again, err := f.replyJob(t, run.JobID, "One more thing.", f.token)
	if err != nil || again.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("reply to a done job = %v, err = %v, want it queued again", again, err)
	}
}

// An eval job replays another job, so it takes no reply.
func TestReplyJobRefusesAnEvalJob(t *testing.T) {
	f := newFixture(t)
	original := f.assign(t, "eval-original")
	f.finishWithChange(t, original.ID, strings.Repeat("f", 40))
	started, err := f.evalClient().StartEval(t.Context(), withToken(connect.NewRequest(&jidokav1.StartEvalRequest{FactoryFiles: candidateFiles, JobIds: []string{original.ID}}), f.token))
	if err != nil || len(started.Msg.Jobs) != 1 {
		t.Fatalf("StartEval = %v, err = %v", started, err)
	}
	if _, err := f.replyJob(t, started.Msg.Jobs[0].EvalJobId, "Hello", f.token); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("reply to an eval job: err = %v", err)
	}
}

// A job's merge gate is on the single job, the list and the board.
func TestJobMergeGateIsOnTheListAndTheBoard(t *testing.T) {
	f := newFixture(t)
	job := f.assign(t, "gate-json-1")
	views := map[string]*jidokav1.ListJobsRequest{
		"list":  {},
		"board": {View: jidokav1.JobListView_JOB_LIST_VIEW_BOARD},
	}

	// Before any merge gate runs, jobs carry none.
	if got := f.getJob(t, job.ID); got.MergeGate != nil {
		t.Fatalf("job = %v", got)
	}
	for name, request := range views {
		if list := f.jobList(t, request); len(list.Jobs) != 1 || list.Jobs[0].MergeGate != nil {
			t.Fatalf("%s = %v", name, list)
		}
	}

	if _, _, err := f.store.Apply(t.Context(), job.ID, prOpened(42, "", &jobs.MergeGate{
		Decision: "human_review",
		Risk:     "high",
		Reason:   "Alters authentication token handling.",
	})); err != nil {
		t.Fatal(err)
	}
	want := &jidokav1.MergeGate{Decision: jidokav1.MergeDecision_MERGE_DECISION_HUMAN_REVIEW, Risk: jidokav1.MergeRisk_MERGE_RISK_HIGH, Reason: "Alters authentication token handling."}
	if got := f.getJob(t, job.ID).MergeGate; got.GetDecision() != want.Decision || got.GetRisk() != want.Risk || got.GetReason() != want.Reason {
		t.Fatalf("job merge gate = %v", got)
	}
	for name, request := range views {
		list := f.jobList(t, request)
		if len(list.Jobs) != 1 {
			t.Fatalf("%s = %v", name, list)
		}
		if got := list.Jobs[0].MergeGate; got.GetDecision() != want.Decision || got.GetRisk() != want.Risk || got.GetReason() != want.Reason {
			t.Fatalf("%s merge gate = %v", name, got)
		}
	}
}

// A pull request waits for its checks while Jidoka holds it to merge. A held one
// waits for a person.
func TestJobPullRequestSaysWhetherItWaitsForChecks(t *testing.T) {
	f := newFixture(t)
	waiting, held := f.assign(t, "shipping-json-1"), f.assign(t, "shipping-json-2")
	views := map[string]*jidokav1.ListJobsRequest{
		"list":  {},
		"board": {View: jidokav1.JobListView_JOB_LIST_VIEW_BOARD},
	}

	// Before a job has a pull request, it has none.
	if got := f.getJob(t, waiting.ID); got.PullRequest != nil {
		t.Fatalf("job = %v", got)
	}

	for id, shipping := range map[string]string{
		waiting.ID: `{"since":"2026-11-27T15:00:00Z","head":"abc"}`,
		held.ID:    `{"since":"2026-11-27T15:00:00Z","head":"abc","hold":"human_review"}`,
	} {
		if _, _, err := f.store.Apply(t.Context(), id, prOpened(42, shipping, nil)); err != nil {
			t.Fatal(err)
		}
	}
	for id, waits := range map[string]bool{waiting.ID: true, held.ID: false} {
		got := f.getJob(t, id)
		if got.State != jidokav1.JobState_JOB_STATE_PR_READY || got.PullRequest.GetNumber() != 42 || got.PullRequest.GetWaitsForChecks() != waits {
			t.Fatalf("job %s = %v, want waits_for_checks = %v", id, got, waits)
		}
		for name, request := range views {
			found := false
			for _, job := range f.jobList(t, request).Jobs {
				if job.Id == id {
					found = true
					if job.PullRequest.GetWaitsForChecks() != waits {
						t.Fatalf("%s job %s = %v, want waits_for_checks = %v", name, id, job, waits)
					}
				}
			}
			if !found {
				t.Fatalf("%s has no job %s", name, id)
			}
		}
	}
}

func TestListPipelinesIncludesDeclaredInputs(t *testing.T) {
	f := newFixture(t)
	staging := "staging"
	empty := ""
	f.server.factory = &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"default": {
				Name:        "default",
				Description: "Default.",
				Steps:       []runnerv1.Step{{Name: "work", Run: "true"}},
			},
			"deploy": {
				Name:        "deploy",
				Description: "Deploy service.",
				Inputs: map[string]factory.Input{
					"environment": {Description: "Target environment", Default: &staging},
					"notes":       {Description: "Optional notes", Default: &empty},
					"ref":         {Description: "Git ref to deploy"},
				},
				Steps: []runnerv1.Step{{Name: "deploy", Run: "true"}},
			},
		},
	}

	listed := f.pipelines(t).Pipelines
	if len(listed) != 2 || len(listed[0].Inputs) != 0 {
		t.Fatalf("pipelines = %v", listed)
	}
	// An input with no default is required, so its default is unset. An optional
	// one that defaults to nothing has an empty default.
	want := []*jidokav1.PipelineInput{
		{Name: "environment", Description: "Target environment", DefaultValue: &staging},
		{Name: "notes", Description: "Optional notes", DefaultValue: &empty},
		{Name: "ref", Description: "Git ref to deploy"},
	}
	requireProtos(t, want, listed[1].Inputs)
	if listed[1].Inputs[2].DefaultValue != nil || listed[1].Inputs[1].DefaultValue == nil {
		t.Fatalf("defaults = %v", listed[1].Inputs)
	}
}

func TestDeleteJob(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	var logs bytes.Buffer
	f.server.auditLog = newAuditLogger(&logs)

	adminTok := f.newToken(t, "admin-op", identity.RoleOperator)
	runTok := f.newScopedToken(t, "run-op", identity.ScopeRun)
	readTok := f.newScopedToken(t, "read-op", identity.ScopeRead)
	runnerTok := f.newToken(t, "runner-op", identity.RoleRunner)

	// A job that has not ended cannot be deleted.
	active := f.assign(t, "del-active")
	if err := f.deleteJob(t, active.ID, adminTok); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("delete of an active job: err = %v", err)
	}

	// A missing job is NOT_FOUND for an admin, PERMISSION_DENIED for any other token, UNAUTHENTICATED without one.
	if err := f.deleteJob(t, "j_missing", ""); codeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("unauthenticated delete: err = %v", err)
	}
	for name, tok := range map[string]string{"run": runTok, "read": readTok, "runner": runnerTok} {
		if err := f.deleteJob(t, "j_missing", tok); codeOf(err) != connect.CodePermissionDenied {
			t.Fatalf("%s delete: err = %v, want PERMISSION_DENIED", name, err)
		}
	}
	if err := f.deleteJob(t, "j_missing", adminTok); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("admin delete of a missing job: err = %v", err)
	}

	// Cancel the active job, so it can be deleted.
	if _, err := f.store.Cancel(t.Context(), active.ID, "admin-op"); err != nil {
		t.Fatal(err)
	}

	// Non-admin tokens are still refused on a job that can be deleted.
	for name, tok := range map[string]string{"run": runTok, "read": readTok, "runner": runnerTok} {
		if err := f.deleteJob(t, active.ID, tok); codeOf(err) != connect.CodePermissionDenied {
			t.Fatalf("%s delete of a deletable job: err = %v, want PERMISSION_DENIED", name, err)
		}
	}

	// An admin deletes it, and it is gone.
	if err := f.deleteJob(t, active.ID, adminTok); err != nil {
		t.Fatalf("admin delete: %v", err)
	}
	if _, err := f.getJobAs(t, active.ID, adminTok); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("get of a deleted job: err = %v, want NOT_FOUND", err)
	}

	// An admin deletes a job with a pull request that is ready.
	prReady := f.assign(t, "del-pr-ready")
	if _, _, err := f.store.Apply(t.Context(), prReady.ID, prOpened(42, "", nil)); err != nil {
		t.Fatal(err)
	}
	if err := f.deleteJob(t, prReady.ID, adminTok); err != nil {
		t.Fatalf("admin delete of a job with a pull request: %v", err)
	}
	if _, err := f.getJobAs(t, prReady.ID, adminTok); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("get of a deleted job: err = %v, want NOT_FOUND", err)
	}

	logOutput := logs.String()
	for _, id := range []string{active.ID, prReady.ID} {
		if !strings.Contains(logOutput, `"action":"job.deleted"`) || !strings.Contains(logOutput, `"target":"`+id+`"`) {
			t.Fatalf("missing job.deleted audit entry for %s in:\n%s", id, logOutput)
		}
	}
}

// The API links each job's pull request through its repository's forge, so
// the web UI never builds a host's URL itself.
func TestJobsCarryTheirPullRequestLink(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	f.github.SetBranchPR("jidoka/"+run.JobID, 42, "OPEN", false)
	completion := runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened PR #42"}}
	f.mustComplete(t, f.token, run.RunID, completion)
	const want = "https://github.com/owner/repo/pull/42"
	if got := f.getJob(t, run.JobID).PullRequest; got.GetUrl() != want || got.GetNumber() != 42 {
		t.Fatalf("job pull request = %v", got)
	}
	for name, request := range map[string]*jidokav1.ListJobsRequest{"list": {}, "board": {View: jidokav1.JobListView_JOB_LIST_VIEW_BOARD}} {
		if list := f.jobList(t, request); len(list.Jobs) != 1 || list.Jobs[0].PullRequest.GetUrl() != want {
			t.Fatalf("%s = %v", name, list)
		}
	}
}

func TestRerunAndReplyRefuseWhenAnotherJobHoldsTheIssue(t *testing.T) {
	f := newFixture(t)
	issueJob := func(key string) jobstore.Job {
		job, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{Source: "api", Repo: "owner/repo", Title: "T", Body: "Do it", Agent: "default", CreatedBy: "alice", SourceKey: key, IssueNumber: 42})
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	a := issueJob("issue-a")
	if _, _, err := f.store.Apply(t.Context(), a.ID, jobs.CannotRun{}); err != nil {
		t.Fatal(err)
	}
	b := issueJob("issue-b")

	check := func(what string, err error) {
		t.Helper()
		if codeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("%s: err = %v, want failed_precondition", what, err)
		}
		message := err.Error()
		if !strings.Contains(message, b.ID) || !strings.Contains(message, "owner/repo#42") || strings.Contains(message, "UNIQUE") || strings.Contains(message, "constraint") {
			t.Fatalf("%s: message = %q", what, message)
		}
	}
	_, err := f.rerunJob(t, a.ID, "", f.token)
	check("rerun", err)
	_, err = f.replyJob(t, a.ID, "again", f.token)
	check("reply", err)
}
