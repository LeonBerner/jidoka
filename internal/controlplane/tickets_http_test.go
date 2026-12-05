package controlplane

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/sources"
	"github.com/LeonBerner/jidoka/internal/tickets"
	"github.com/LeonBerner/jidoka/internal/triggers"
)

func (f *fixture) connect(t *testing.T) {
	t.Helper()
	f.server.intake.Repositories = []string{"owner/repo"}
}

func decodeTicket(t *testing.T, body []byte) tickets.Ticket {
	t.Helper()
	var view tickets.Ticket
	if err := json.Unmarshal(body, &view); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return view
}

func TestCreateJobReportsWhetherItCreatedTheJob(t *testing.T) {
	f := newFixture(t)
	first := f.assign(t, "r1")
	if first.CreatedBy != "runner-1" || first.State != tickets.StateWorking || first.Title != "T" {
		t.Fatalf("ticket = %+v", first)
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
	if _, _, err := f.store.Apply(t.Context(), second.ID, tickets.StateWorking, tickets.Transition{State: tickets.StateFailed}); err != nil {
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

	// Create 3 active tickets first, then 207 finished tickets (210 total, past the old 200 cliff).
	activeIDs := map[string]bool{}
	for i := range 3 {
		created, _, err := f.store.CreateTicket(t.Context(), tickets.NewTicket{
			Source: "api", Origin: "api", Repo: "owner/repo", Title: fmt.Sprintf("Active %d", i), Body: "Do it", Agent: "default", CreatedBy: "alice", SourceKey: fmt.Sprintf("api:a:%d", i),
		})
		if err != nil {
			t.Fatal(err)
		}
		activeIDs[created.ID] = true
	}
	for i := range 207 {
		created, _, err := f.store.CreateTicket(t.Context(), tickets.NewTicket{
			Source: "api", Origin: "api", Repo: "owner/repo", Title: fmt.Sprintf("Done %d", i), Body: "Do it", Agent: "default", CreatedBy: "alice", SourceKey: fmt.Sprintf("api:d:%d", i),
		})
		if err != nil {
			t.Fatal(err)
		}
		state := tickets.StateDone
		if i%2 == 1 {
			state = tickets.StateFailed
		}
		if _, _, err := f.store.Apply(t.Context(), created.ID, tickets.StateWorking, tickets.Transition{State: state}); err != nil {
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
	listed, err := f.store.ListTickets(t.Context(), tickets.TicketFilter{})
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
	if _, err := f.getJobAs(t, "t_missing", f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("err = %v", err)
	}
}

func TestCancelConflictsOnceEnded(t *testing.T) {
	f := newFixture(t)
	ticket := f.assign(t, "r1")
	cancelled, err := f.cancelJob(t, ticket.ID, f.token)
	if err != nil || cancelled.State != jidokav1.JobState_JOB_STATE_CANCELLED {
		t.Fatalf("cancelled = %v, err = %v", cancelled, err)
	}
	if _, err := f.cancelJob(t, ticket.ID, f.token); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("second cancel: err = %v", err)
	}
	if _, err := f.cancelJob(t, "t_missing", f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing: err = %v", err)
	}
}

func TestListRunEventsPage(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	if response, body := f.call(t, http.MethodPost, "/api/v1/runs/"+run.RunID+"/events", f.token, map[string]any{"events": []map[string]any{{"sequence": 1, "type": "assistant"}, {"sequence": 2, "type": "assistant"}}}); response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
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
	if response, body := f.call(t, http.MethodPost, "/api/v1/runs/"+run.RunID+"/complete", f.token, runnerv1.Completion{State: tickets.RunFailed, Error: "step publish: GitHub rejected the push", Patch: patch}); response.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	got, err := f.getRunPatch(t, run.RunID, f.token)
	if err != nil || !bytes.Equal(got.Patch, patch) || got.FileName != run.TicketID+".patch" {
		t.Fatalf("patch = %d bytes, file name %q, err = %v", len(got.GetPatch()), got.GetFileName(), err)
	}
	if detail := f.jobDetail(t, run.TicketID); !detail.Runs[0].HasPatch {
		t.Fatalf("run = %v", detail.Runs[0])
	}
	if _, err := f.getRunPatch(t, "run_missing", f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing run: err = %v", err)
	}
}

func TestPatchNameKeepsOnlySafeCharacters(t *testing.T) {
	if got := patchName(`t_1"; x=y`); got != "t_1xy.patch" {
		t.Fatalf("name = %q", got)
	}
	if got := patchName(`"`); got != "change.patch" {
		t.Fatalf("name = %q", got)
	}
}

func TestLedgerRoute(t *testing.T) {
	f := newFixture(t)
	f.assign(t, "r1")
	read := func(query string) tickets.Ledger {
		t.Helper()
		response, body := f.call(t, http.MethodGet, "/api/v1/ledger"+query, f.token, nil)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("status = %d: %s", response.StatusCode, body)
		}
		var ledger tickets.Ledger
		if err := json.Unmarshal(body, &ledger); err != nil {
			t.Fatal(err)
		}
		return ledger
	}
	if ledger := read("?repo=owner/repo&since=2026-06-01T00:00:00Z"); ledger.MergedPRs != 0 {
		t.Fatalf("ledger = %+v", ledger)
	}
	if response, _ := f.call(t, http.MethodGet, "/api/v1/ledger?since=yesterday", f.token, nil); response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d", response.StatusCode)
	}
}

func TestUsageRoute(t *testing.T) {
	f := newFixture(t)
	response, body := f.call(t, http.MethodGet, "/api/v1/usage", f.token, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	var usage tickets.Usage
	if err := json.Unmarshal(body, &usage); err != nil {
		t.Fatal(err)
	}
	if len(usage.Days) != 14 || usage.Days[13].Day != time.Now().UTC().Format(time.DateOnly) {
		t.Fatalf("usage = %+v", usage)
	}
	if response, _ := f.call(t, http.MethodGet, "/api/v1/usage", "", nil); response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d", response.StatusCode)
	}
}

func TestAutomationRoutes(t *testing.T) {
	f := newFixture(t)
	if err := f.store.AddProject(t.Context(), "owner/repo", "alice"); err != nil {
		t.Fatal(err)
	}
	cron, err := triggers.ParseCron("0 9 * * *", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	f.server.schedule.Automations = []factory.Automation{{Name: "nightly", Repo: "owner/repo", Preset: "default", Prompt: "Do the nightly work", Cron: cron}}
	response, body := f.call(t, http.MethodGet, "/api/v1/automations", f.token, nil)
	if response.StatusCode != http.StatusOK || !strings.Contains(string(body), `"next_due"`) || strings.Contains(string(body), "last_ticket") {
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	var listed struct {
		Automations []sources.AutomationStatus `json:"automations"`
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Automations) != 1 || listed.Automations[0].Name != "nightly" || listed.Automations[0].Repo != "owner/repo" || listed.Automations[0].Agent != "default" || listed.Automations[0].Schedule != "0 9 * * *" || listed.Automations[0].Timezone != "UTC" || listed.Automations[0].Prompt != "Do the nightly work" {
		t.Fatalf("automations = %+v", listed.Automations)
	}

	response, body = f.call(t, http.MethodPost, "/api/v1/automations/nightly/run", f.token, nil)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	first := decodeTicket(t, body)
	if first.Source != "schedule:nightly" || first.CreatedBy != "runner-1" {
		t.Fatalf("ticket = %+v", first)
	}
	entries, err := f.store.Entries(t.Context(), first.ID)
	if err != nil || len(entries) != 1 || entries[0].Body != "Do the nightly work" {
		t.Fatalf("entries = %+v, err = %v", entries, err)
	}
	response, body = f.call(t, http.MethodPost, "/api/v1/automations/nightly/run", f.token, nil)
	if response.StatusCode != http.StatusOK || decodeTicket(t, body).ID != first.ID {
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	if response, _ := f.call(t, http.MethodPost, "/api/v1/automations/missing/run", f.token, nil); response.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d", response.StatusCode)
	}
	if _, _, err := f.store.Apply(t.Context(), first.ID, tickets.StateWorking, tickets.Transition{State: tickets.StateDone, Message: "Checked 3 PRs"}); err != nil {
		t.Fatal(err)
	}
	response, body = f.call(t, http.MethodGet, "/api/v1/automations", f.token, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Automations) != 1 || listed.Automations[0].LastTicket == nil || listed.Automations[0].LastTicket.ID != first.ID || listed.Automations[0].LastTicket.State != tickets.StateDone || listed.Automations[0].LastTicket.Outcome != "Checked 3 PRs" {
		t.Fatalf("automations = %+v", listed.Automations)
	}

	// An edited prompt overrides this run only without changing the saved prompt.
	response, body = f.call(t, http.MethodPost, "/api/v1/automations/nightly/run", f.token, map[string]string{"prompt": "  Focus only on flaky tests  "})
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("edited run status = %d: %s", response.StatusCode, body)
	}
	edited := decodeTicket(t, body)
	if edited.ID == first.ID {
		t.Fatalf("expected a new ticket, got %s", edited.ID)
	}
	entries, err = f.store.Entries(t.Context(), edited.ID)
	if err != nil || len(entries) != 1 || entries[0].Body != "Focus only on flaky tests" {
		t.Fatalf("edited entries = %+v, err = %v", entries, err)
	}
	response, body = f.call(t, http.MethodGet, "/api/v1/automations", f.token, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		t.Fatal(err)
	}
	if listed.Automations[0].Prompt != "Do the nightly work" {
		t.Fatalf("saved prompt changed to %q", listed.Automations[0].Prompt)
	}

	// End the edited run, then confirm an empty JSON object falls back to the saved prompt.
	if _, err := f.store.Cancel(t.Context(), edited.ID, "test"); err != nil {
		t.Fatal(err)
	}
	response, body = f.call(t, http.MethodPost, "/api/v1/automations/nightly/run", f.token, map[string]any{})
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("empty object run status = %d: %s", response.StatusCode, body)
	}
	fallback := decodeTicket(t, body)
	entries, err = f.store.Entries(t.Context(), fallback.ID)
	if err != nil || len(entries) != 1 || entries[0].Body != "Do the nightly work" {
		t.Fatalf("fallback entries = %+v, err = %v", entries, err)
	}

	// Reject a blank prompt override or malformed JSON body.
	if response, body := f.call(t, http.MethodPost, "/api/v1/automations/nightly/run", f.token, map[string]string{"prompt": "   "}); response.StatusCode != http.StatusBadRequest {
		t.Fatalf("blank prompt status = %d: %s", response.StatusCode, body)
	}
	badReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.http.URL+"/api/v1/automations/nightly/run", strings.NewReader("{bad"))
	if err != nil {
		t.Fatal(err)
	}
	badReq.Header.Set("Authorization", "Bearer "+f.token)
	badResp, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed json status = %d", badResp.StatusCode)
	}
}

func TestAutomationCRUDAndRunOverrides(t *testing.T) {
	f := newFixture(t)
	if err := f.store.AddProject(t.Context(), "owner/repo", "alice"); err != nil {
		t.Fatal(err)
	}
	if err := f.store.AddProject(t.Context(), "owner/other", "alice"); err != nil {
		t.Fatal(err)
	}
	cron, err := triggers.ParseCron("0 9 * * *", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	f.server.schedule.Automations = []factory.Automation{{Name: "from-file", Repo: "owner/repo", Preset: "default", Prompt: "File prompt", Cron: cron}}

	// Reject colliding with a file automation or invalid inputs.
	if resp, body := f.call(t, http.MethodPost, "/api/v1/automations", f.token, map[string]string{
		"name": "from-file", "repo": "owner/repo", "preset": "default", "prompt": "Clash",
	}); resp.StatusCode != http.StatusConflict {
		t.Fatalf("file clash = %d %s", resp.StatusCode, body)
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/automations", f.token, map[string]string{
		"name": "bad-tz", "repo": "owner/repo", "preset": "default", "prompt": "Go", "timezone": "UTC",
	}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("timezone without schedule = %d %s", resp.StatusCode, body)
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/automations", f.token, map[string]string{
		"name": "bad-harness", "repo": "owner/repo", "preset": "default", "prompt": "Go", "harness": "unknown",
	}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad harness = %d %s", resp.StatusCode, body)
	}

	// Create a manual-only automation with harness and model.
	resp, body := f.call(t, http.MethodPost, "/api/v1/automations", f.token, map[string]string{
		"name":    "codex-audit",
		"repo":    "owner/repo",
		"preset":  "default",
		"harness": "codex",
		"model":   "gpt-5-codex",
		"prompt":  "Audit the repo.",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create = %d %s", resp.StatusCode, body)
	}

	// List returns both file (editable=false) and UI (editable=true, no next_due).
	resp, body = f.call(t, http.MethodGet, "/api/v1/automations", f.token, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list = %d %s", resp.StatusCode, body)
	}
	var listed struct {
		Automations []sources.AutomationStatus `json:"automations"`
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Automations) != 2 {
		t.Fatalf("automations = %+v", listed.Automations)
	}
	uiItem, fileItem := listed.Automations[0], listed.Automations[1]
	if uiItem.Name != "codex-audit" || !uiItem.Editable || uiItem.NextDue != nil || uiItem.Harness != "codex" || uiItem.Model != "gpt-5-codex" {
		t.Fatalf("uiItem = %+v", uiItem)
	}
	if fileItem.Name != "from-file" || fileItem.Editable || fileItem.NextDue == nil {
		t.Fatalf("fileItem = %+v", fileItem)
	}

	// Update UI automation (omitting timezone defaults cleanly to UTC); reject editing or deleting file automation.
	resp, body = f.call(t, http.MethodPut, "/api/v1/automations/codex-audit", f.token, map[string]string{
		"repo":     "owner/other",
		"preset":   "default",
		"harness":  "claude",
		"model":    "opus",
		"schedule": "0 8 * * 1-5",
		"prompt":   "Updated audit prompt.",
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"timezone":"UTC"`) {
		t.Fatalf("update = %d %s", resp.StatusCode, body)
	}
	if resp, body := f.call(t, http.MethodPut, "/api/v1/automations/from-file", f.token, map[string]string{
		"repo": "owner/repo", "preset": "default", "prompt": "No",
	}); resp.StatusCode != http.StatusConflict {
		t.Fatalf("edit file = %d %s", resp.StatusCode, body)
	}
	if resp, body := f.call(t, http.MethodDelete, "/api/v1/automations/from-file", f.token, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("delete file = %d %s", resp.StatusCode, body)
	}

	// Run with per-run overrides and verify ticket & job detail reflect them.
	resp, body = f.call(t, http.MethodPost, "/api/v1/automations/codex-audit/run", f.token, map[string]string{
		"repo":    "owner/repo",
		"preset":  "default",
		"harness": "codex",
		"model":   "gpt-5.3-codex",
		"prompt":  "One-off Codex run.",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("run override = %d %s", resp.StatusCode, body)
	}
	started := decodeTicket(t, body)
	if started.Repo != "owner/repo" || started.Harness != "codex" || started.Model != "gpt-5.3-codex" {
		t.Fatalf("started = %+v", started)
	}
	if _, err := f.store.Cancel(t.Context(), started.ID, "test"); err != nil {
		t.Fatal(err)
	}

	// Disconnecting the automation's saved project blocks running it until updated or reconnected.
	if removed, err := f.store.RemoveProject(t.Context(), "owner/other"); err != nil || !removed {
		t.Fatalf("remove project = %v, %v", removed, err)
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/automations/codex-audit/run", f.token, nil); resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "not connected") {
		t.Fatalf("run disconnected = %d %s", resp.StatusCode, body)
	}

	// Delete UI automation.
	if resp, body := f.call(t, http.MethodDelete, "/api/v1/automations/codex-audit", f.token, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete = %d %s", resp.StatusCode, body)
	}
	if resp, body := f.call(t, http.MethodDelete, "/api/v1/automations/codex-audit", f.token, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("second delete = %d %s", resp.StatusCode, body)
	}
}

func TestRerunJobAndPipelineSteps(t *testing.T) {
	f := newFixture(t)
	ticket := f.assign(t, "r1")
	detail := f.jobDetail(t, ticket.ID)
	if len(detail.Steps) != 1 || detail.Steps[0].Name != "work" {
		t.Fatalf("steps = %v", detail.Steps)
	}
	if _, err := f.rerunJob(t, ticket.ID, "", f.token); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("working: err = %v", err)
	}
	if _, _, err := f.store.Apply(t.Context(), ticket.ID, tickets.StateWorking, tickets.Transition{State: tickets.StateFailed}); err != nil {
		t.Fatal(err)
	}
	rerun, err := f.rerunJob(t, ticket.ID, "", f.token)
	if err != nil || rerun.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("rerun = %v, err = %v", rerun, err)
	}
	if _, err := f.rerunJob(t, ticket.ID, "", ""); codeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("no token: err = %v", err)
	}
	if _, err := f.rerunJob(t, "t_missing", "", f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("missing: err = %v", err)
	}
}

func TestStatsRoute(t *testing.T) {
	f := newFixture(t)
	f.assign(t, "r1")
	response, body := f.call(t, http.MethodGet, "/api/v1/stats?days=7", f.token, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	var stats tickets.Stats
	if err := json.Unmarshal(body, &stats); err != nil {
		t.Fatal(err)
	}
	if stats.Days != 7 || len(stats.Daily) != 7 || stats.Jobs.Total != 1 || stats.Jobs.Active != 1 || len(stats.Repos) != 1 {
		t.Fatalf("stats = %+v", stats)
	}
	// The dashboard reads these even when nothing has merged yet.
	for _, field := range []string{`"cycle":{"merged":0,`, `"touches":{"replies":0,`, `"steward":{"retries":0,"rescued":0}`, `"prs":{"opened":0,`, `"merge_gate":{"evaluated":0,`, `"steps":[]`, `"steps":{}`, `"models":[]`, `"model_steps":[]`, `"month_spend":{`, `"repositories":["owner/repo"]`} {
		if !strings.Contains(string(body), field) {
			t.Fatalf("stats lack %s: %s", field, body)
		}
	}
	for _, query := range []string{"?days=0", "?days=91", "?days=week"} {
		if response, _ := f.call(t, http.MethodGet, "/api/v1/stats"+query, f.token, nil); response.StatusCode != http.StatusBadRequest {
			t.Fatalf("%s: status = %d", query, response.StatusCode)
		}
	}
	if response, _ := f.call(t, http.MethodGet, "/api/v1/stats", "", nil); response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d", response.StatusCode)
	}
}

func TestStatsRouteFiltersByRepoAndReportsModelsAndSpend(t *testing.T) {
	f := newFixture(t)
	f.server.intake.Repositories = []string{"owner/app", "owner/api"}
	ctx := t.Context()

	assignRepo := func(id, repo string) tickets.Ticket {
		t.Helper()
		request := promptJob(id)
		request.Repository, request.Title = repo, "T "+id
		request.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "Do it"}
		created, err := f.createJob(t, f.token, request)
		if err != nil {
			t.Fatal(err)
		}
		ticket, err := f.store.Ticket(ctx, created.Job.Id)
		if err != nil {
			t.Fatal(err)
		}
		return ticket
	}
	complete := func(ticket tickets.Ticket, merged bool, gate *tickets.MergeGate, stages ...runnerv1.StageResult) {
		t.Helper()
		if _, err := f.store.QueueRun(ctx, ticket.ID, runnerv1.StepsHarness, "", nil); err != nil {
			t.Fatal(err)
		}
		claim, err := f.store.ClaimRun(ctx, "runner-1", []string{runnerv1.StepsHarness}, time.Now().Add(time.Hour), func(_ tickets.Run, cand tickets.Ticket) bool { return cand.ID == ticket.ID })
		if err != nil || claim == nil {
			t.Fatalf("claim = %v, err = %v", claim, err)
		}
		tokens, cost := runnerv1.Totals(stages)
		now := time.Now().UTC()
		transition := tickets.Transition{State: tickets.StatePRReady, PRNumber: 1, PROpenedAt: &now, MergeGate: gate}
		if merged {
			transition.State = tickets.StateDone
			transition.MergedAt = &now
		}
		if _, _, err := f.store.CompleteRun(ctx, tickets.RunCompletion{RunID: claim.Run.ID, Status: tickets.RunSucceeded, Tokens: tokens, Cost: cost, Stages: stages}, func(tickets.Ticket, string) tickets.Transition {
			return transition
		}); err != nil {
			t.Fatal(err)
		}
	}

	appTicket := assignRepo("r-app", "owner/app")
	apiTicket := assignRepo("r-api", "owner/api")
	tok1, cost1 := int64(10_000), 1.25
	tok2 := int64(25_000)
	complete(appTicket, true, &tickets.MergeGate{Decision: "approve", Risk: "low", Reason: "Small test-backed fix."},
		runnerv1.StageResult{Name: "implement", State: tickets.RunSucceeded, DurationMillis: 40_000, Tokens: &tok1, Cost: &cost1, Agents: []runnerv1.Agent{{Name: "coder", Harness: "claude", Model: "claude-opus-5-5"}}},
		runnerv1.StageResult{Name: "review", State: tickets.RunSucceeded, DurationMillis: 20_000, Tokens: &tok2, CostUnknown: true, Agents: []runnerv1.Agent{{Name: "review", Harness: "agy", Model: "gemini-4-neon-high"}}})
	tok3, cost3 := int64(5_000), 0.50
	complete(apiTicket, false, &tickets.MergeGate{Decision: "human_review", Risk: "high", Reason: "Tripwire: touches auth middleware."},
		runnerv1.StageResult{Name: "implement", State: tickets.RunSucceeded, DurationMillis: 15_000, Tokens: &tok3, Cost: &cost3, Agents: []runnerv1.Agent{{Name: "coder", Harness: "claude", Model: "claude-opus-5-5"}}})

	getStats := func(query string) tickets.Stats {
		t.Helper()
		response, body := f.call(t, http.MethodGet, "/api/v1/stats"+query, f.token, nil)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s: status = %d: %s", query, response.StatusCode, body)
		}
		var stats tickets.Stats
		if err := json.Unmarshal(body, &stats); err != nil {
			t.Fatal(err)
		}
		return stats
	}

	all := getStats("?days=7")
	if all.Jobs.Total != 2 || len(all.Repositories) != 2 || len(all.Models) != 2 || len(all.ModelSteps) != 2 || all.Cost != 1.75 || all.CostUnknown != 1 || all.MonthSpend.Cost != 1.75 || all.CostPerMergedPR == nil || *all.CostPerMergedPR != 1.75 {
		t.Fatalf("all = %+v", all)
	}
	if all.MergeGate != (tickets.StatsMergeGate{Evaluated: 2, Approved: 1, AutoMerged: 1, HeldTripwire: 1, LowRisk: 1, HighRisk: 1}) {
		t.Fatalf("all merge_gate = %+v", all.MergeGate)
	}

	app := getStats("?days=7&repo=owner/app")
	if app.Repo != "owner/app" || len(app.Repositories) != 2 || app.Jobs.Total != 1 || app.Cost != 1.25 || app.CostUnknown != 1 || app.MonthSpend.Cost != 1.25 || app.CostPerMergedPR == nil || *app.CostPerMergedPR != 1.25 || len(app.Models) != 2 {
		t.Fatalf("app = %+v", app)
	}
	if app.MergeGate != (tickets.StatsMergeGate{Evaluated: 1, Approved: 1, AutoMerged: 1, LowRisk: 1}) {
		t.Fatalf("app merge_gate = %+v", app.MergeGate)
	}

	api := getStats("?days=7&repo=owner/api")
	if api.Repo != "owner/api" || api.Jobs.Total != 1 || api.Cost != 0.50 || api.CostUnknown != 0 || api.CostPerMergedPR != nil || len(api.Models) != 1 || api.Models[0].Harness != "claude" {
		t.Fatalf("api = %+v", api)
	}
	if api.MergeGate != (tickets.StatsMergeGate{Evaluated: 1, HeldTripwire: 1, HighRisk: 1}) {
		t.Fatalf("api merge_gate = %+v", api.MergeGate)
	}
}

func TestPresetsRouteListsEachPresetsSteps(t *testing.T) {
	f := newFixture(t)
	f.server.presets = presetViews(&factory.Factory{
		Presets: map[string]factory.Preset{
			"spec":    {Name: "spec", Description: "Write a spec.", Steps: []runnerv1.Step{{Name: "checkout", Run: "checkout.sh"}, {Name: "write", Run: "jidoka agent writer"}}},
			"default": {Name: "default", Description: "Do the work.", Steps: []runnerv1.Step{{Name: "work", Run: "review.sh"}}},
		},
		Agents: map[string]harness.Agent{
			"writer": {Name: "writer", Harness: "claude"},
			"review": {Name: "review", Harness: "agy", Model: "gemini-4-neon-high"},
			"revise": {Name: "revise", Harness: "codex"},
		},
		Files: map[string]string{"scripts/review.sh": "#!/bin/sh\njidoka agent review\njidoka   agent revise\njidoka agent ghost\n"},
	})
	response, body := f.call(t, http.MethodGet, "/api/v1/presets", f.token, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	// Each step names its command, referenced scripts, and the agents it runs.
	items := `[` +
		`{"name":"default","description":"Do the work.","steps":[{"name":"work","run":"review.sh","scripts":[{"path":"scripts/review.sh","content":"#!/bin/sh\njidoka agent review\njidoka   agent revise\njidoka agent ghost\n"}],"agents":[{"name":"review","harness":"agy","model":"gemini-4-neon-high"},{"name":"revise","harness":"codex"}]}]},` +
		`{"name":"spec","description":"Write a spec.","steps":[{"name":"checkout","run":"checkout.sh","agents":[]},{"name":"write","run":"jidoka agent writer","agents":[{"name":"writer","harness":"claude"}]}]}]`
	want := `{"default":"default","pipelines":` + items + `,"presets":` + items + `}`
	if strings.TrimSpace(string(body)) != want {
		t.Fatalf("body = %s\nwant = %s", body, want)
	}
	if response, _ := f.call(t, http.MethodGet, "/api/v1/presets", "", nil); response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("signed out status = %d", response.StatusCode)
	}
}

func TestPresetsRouteResolvesExtendsAndHarnessModelOverrides(t *testing.T) {
	f := newFixture(t)
	loaded := &factory.Factory{
		Presets: map[string]factory.Preset{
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
	f.server.factory = loaded
	f.server.presets = presetViews(loaded)

	response, body := f.call(t, http.MethodGet, "/api/v1/presets", f.token, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	items := `[` +
		`{"name":"default","description":"Default pipeline.","timeout_millis":3600000,"steps":[` +
		`{"name":"checkout","run":"checkout.sh","timeout_millis":300000,"agents":[]},` +
		`{"name":"implement","run":"jidoka agent implement","agents":[{"name":"implement","harness":"claude"}]},` +
		`{"name":"review","run":"review.sh","scripts":[{"path":"scripts/review.sh","content":"#!/bin/sh\njidoka agent review\n"}],"agents":[{"name":"review","harness":"claude","model":"sonnet"}]}]},` +
		`{"name":"neon","description":"Default pipeline on Antigravity (Gemini 4 Neon).","extends":"default","harness":"agy","model":"gemini-4-neon-high","timeout_millis":3600000,"steps":[` +
		`{"name":"checkout","run":"checkout.sh","timeout_millis":300000,"agents":[]},` +
		`{"name":"implement","run":"jidoka agent implement","agents":[{"name":"implement","harness":"agy","model":"gemini-4-neon-high"}]},` +
		`{"name":"review","run":"review.sh","scripts":[{"path":"scripts/review.sh","content":"#!/bin/sh\njidoka agent review\n"}],"agents":[{"name":"review","harness":"claude","model":"opus"}]}]}]`
	want := `{"default":"default","pipelines":` + items + `,"presets":` + items + `}`
	if strings.TrimSpace(string(body)) != want {
		t.Fatalf("body = %s\nwant = %s", body, want)
	}
}

// ENG-132: Run again straight after Cancel must not revive the cancelled run.
func TestRerunConflictsUntilTheCancelledRunStops(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	runPath := "/api/v1/runs/" + run.RunID
	if _, err := f.cancelJob(t, run.TicketID, f.token); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := f.rerunJob(t, run.TicketID, "", f.token); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("rerun while the run is still going: err = %v", err)
	}
	response, body := f.call(t, http.MethodPost, runPath+"/heartbeat", f.token, struct{}{})
	var beat runnerv1.HeartbeatResponse
	if response.StatusCode != http.StatusOK || json.Unmarshal(body, &beat) != nil || !beat.Cancel {
		t.Fatalf("heartbeat = %d: %s", response.StatusCode, body)
	}
	completion := runnerv1.Completion{State: tickets.RunSucceeded, Report: &runnerv1.Report{Outcome: "no_change", Summary: "Old result"}}
	if response, body := f.call(t, http.MethodPost, runPath+"/complete", f.token, completion); response.StatusCode != http.StatusNoContent {
		t.Fatalf("complete = %d: %s", response.StatusCode, body)
	}
	rerun, err := f.rerunJob(t, run.TicketID, "", f.token)
	if err != nil || rerun.State != jidokav1.JobState_JOB_STATE_QUEUED {
		t.Fatalf("rerun = %v, err = %v", rerun, err)
	}
	if report, err := f.store.LastReport(t.Context(), run.TicketID); err != nil || report != "" {
		t.Fatalf("the cancelled run's report landed: %q, %v", report, err)
	}
}

// A job's merge gate is on the single job, the list and the board.
func TestJobMergeGateIsOnTheListAndTheBoard(t *testing.T) {
	f := newFixture(t)
	ticket := f.assign(t, "gate-json-1")
	views := map[string]*jidokav1.ListJobsRequest{
		"list":  {},
		"board": {View: jidokav1.JobListView_JOB_LIST_VIEW_BOARD},
	}

	// Before any merge gate runs, jobs carry none.
	if got := f.getJob(t, ticket.ID); got.MergeGate != nil {
		t.Fatalf("job = %v", got)
	}
	for name, request := range views {
		if list := f.jobList(t, request); len(list.Jobs) != 1 || list.Jobs[0].MergeGate != nil {
			t.Fatalf("%s = %v", name, list)
		}
	}

	if _, _, err := f.store.Apply(t.Context(), ticket.ID, tickets.StateWorking, tickets.Transition{
		State:    tickets.StatePRReady,
		PRNumber: 42,
		MergeGate: &tickets.MergeGate{
			Decision: "human_review",
			Risk:     "high",
			Reason:   "Alters authentication token handling.",
		},
	}); err != nil {
		t.Fatal(err)
	}
	want := &jidokav1.MergeGate{Decision: jidokav1.MergeDecision_MERGE_DECISION_HUMAN_REVIEW, Risk: jidokav1.MergeRisk_MERGE_RISK_HIGH, Reason: "Alters authentication token handling."}
	if got := f.getJob(t, ticket.ID).MergeGate; got.GetDecision() != want.Decision || got.GetRisk() != want.Risk || got.GetReason() != want.Reason {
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
		if _, _, err := f.store.Apply(t.Context(), id, tickets.StateWorking, tickets.Transition{State: tickets.StatePRReady, PRNumber: 42, Shipping: shipping}); err != nil {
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

func TestPresetsRouteIncludesDeclaredInputs(t *testing.T) {
	f := newFixture(t)
	staging := "staging"
	empty := ""
	loaded := &factory.Factory{
		Presets: map[string]factory.Preset{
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
	f.server.factory = loaded
	f.server.presets = presetViews(loaded)

	response, body := f.call(t, http.MethodGet, "/api/v1/presets", f.token, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d: %s", response.StatusCode, body)
	}
	var payload struct {
		Presets []struct {
			Name   string                     `json:"name"`
			Inputs map[string]json.RawMessage `json:"inputs"`
		} `json:"presets"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	if len(payload.Presets) != 2 || payload.Presets[0].Inputs != nil {
		t.Fatalf("presets = %s", body)
	}
	deployInputs := payload.Presets[1].Inputs
	if string(deployInputs["environment"]) != `{"description":"Target environment","default":"staging"}` {
		t.Fatalf("environment = %s", deployInputs["environment"])
	}
	if string(deployInputs["notes"]) != `{"description":"Optional notes","default":""}` {
		t.Fatalf("notes = %s", deployInputs["notes"])
	}
	if string(deployInputs["ref"]) != `{"description":"Git ref to deploy"}` {
		t.Fatalf("ref = %s", deployInputs["ref"])
	}
}

func TestDeleteJob(t *testing.T) {
	f := newFixture(t)
	f.connect(t)
	var logs bytes.Buffer
	f.server.auditLog = newAuditLogger(&logs)

	adminTok := f.newToken(t, "admin-op", tickets.RoleOperator)
	runTok := f.newScopedToken(t, "run-op", tickets.ScopeRun)
	readTok := f.newScopedToken(t, "read-op", tickets.ScopeRead)
	runnerTok := f.newToken(t, "runner-op", tickets.RoleRunner)

	// A job that has not ended cannot be deleted.
	active := f.assign(t, "del-active")
	if err := f.deleteJob(t, active.ID, adminTok); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("delete of an active job: err = %v", err)
	}

	// A missing job is NOT_FOUND for an admin, PERMISSION_DENIED for any other token, UNAUTHENTICATED without one.
	if err := f.deleteJob(t, "t_missing", ""); codeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("unauthenticated delete: err = %v", err)
	}
	for name, tok := range map[string]string{"run": runTok, "read": readTok, "runner": runnerTok} {
		if err := f.deleteJob(t, "t_missing", tok); codeOf(err) != connect.CodePermissionDenied {
			t.Fatalf("%s delete: err = %v, want PERMISSION_DENIED", name, err)
		}
	}
	if err := f.deleteJob(t, "t_missing", adminTok); codeOf(err) != connect.CodeNotFound {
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
	if _, _, err := f.store.Apply(t.Context(), prReady.ID, tickets.StateWorking, tickets.Transition{State: tickets.StatePRReady, PRNumber: 42}); err != nil {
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
	f.github.SetBranchPR("jidoka/"+run.TicketID, 42, "OPEN", false)
	completion := runnerv1.Completion{State: tickets.RunSucceeded, Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened PR #42"}}
	if response, body := f.call(t, http.MethodPost, "/api/v1/runs/"+run.RunID+"/complete", f.token, completion); response.StatusCode != http.StatusNoContent {
		t.Fatalf("complete = %d: %s", response.StatusCode, body)
	}
	const want = "https://github.com/owner/repo/pull/42"
	if got := f.getJob(t, run.TicketID).PullRequest; got.GetUrl() != want || got.GetNumber() != 42 {
		t.Fatalf("job pull request = %v", got)
	}
	for name, request := range map[string]*jidokav1.ListJobsRequest{"list": {}, "board": {View: jidokav1.JobListView_JOB_LIST_VIEW_BOARD}} {
		if list := f.jobList(t, request); len(list.Jobs) != 1 || list.Jobs[0].PullRequest.GetUrl() != want {
			t.Fatalf("%s = %v", name, list)
		}
	}
}
