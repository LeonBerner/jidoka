package controlplane

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func gatedFactory() *factory.Factory {
	return &factory.Factory{
		Pipelines: map[string]factory.Pipeline{
			"default": {
				Name: "default",
				Steps: []runnerv1.Step{
					{Name: "checkout", Run: "true"},
					{Name: "spec", Run: "true"},
					{Name: "approve-spec", Gate: &runnerv1.Gate{Message: "Build this spec?", Details: "spec.md", TimeoutMillis: int64((24 * time.Hour).Milliseconds())}},
					{Name: "implement", Run: "true"},
					{Name: "publish", Run: "true"},
				},
			},
		},
		Files: map[string]string{},
	}
}

// pauseJobAtGate creates a job, runs it, and completes the run at the gate step
// with a saved checkpoint and gate details so the job enters StateWaiting.
func pauseJobAtGate(t *testing.T, f *fixture, key, details string) jobstore.Job {
	t.Helper()
	created := f.run(t, key)
	if _, err := f.store.QueueRun(t.Context(), created.Id, runnerv1.StepsHarness, nil); err != nil {
		t.Fatal(err)
	}
	runReq, err := f.server.engine.Assign(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || runReq == nil || runReq.JobID != created.Id {
		t.Fatalf("assign = %+v (want ticket %s), err = %v", runReq, created.Id, err)
	}
	completion := runnerv1.Completion{
		State:       string(runs.Waiting),
		GateStep:    "approve-spec",
		GateDetails: details,
		Checkpoint: &runnerv1.Checkpoint{
			FailedStep:   "approve-spec",
			HeadSHA:      "1111111",
			BaseRef:      "origin/main",
			BaseSHA:      "0000000",
			Patch:        []byte("spec-patch"),
			ControlFiles: map[string]string{"spec.md": details},
		},
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "step", State: "succeeded"},
			{Name: "spec", Kind: "step", State: "succeeded"},
			{Name: "approve-spec", Kind: "gate", State: runnerv1.StageWaiting},
			{Name: "implement", Kind: "step", State: runnerv1.StageSkipped},
			{Name: "publish", Kind: "step", State: runnerv1.StageSkipped},
		},
	}
	if resp, body := f.call(t, http.MethodPost, "/api/v1/runs/"+runReq.RunID+"/complete", f.token, completion); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("complete waiting status = %d: %s", resp.StatusCode, body)
	}
	tk, err := f.store.Job(t.Context(), created.Id)
	if err != nil {
		t.Fatal(err)
	}
	if tk.State != jobs.Waiting {
		t.Fatalf("ticket state = %q, want waiting", tk.State)
	}
	return tk
}

func (f *fixture) callRaw(t *testing.T, method, path, token, contentType string, body []byte) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, f.http.URL+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := f.http.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, data
}

type auditRecord struct {
	Audit     bool   `json:"audit"`
	Action    string `json:"action"`
	ActorID   string `json:"actor_id"`
	ActorName string `json:"actor_name"`
	Target    string `json:"target"`
	Outcome   string `json:"outcome"`
}

func parseAuditRecords(t *testing.T, raw string) []auditRecord {
	t.Helper()
	var out []auditRecord
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] != '{' {
			continue
		}
		var rec auditRecord
		if err := json.Unmarshal([]byte(line), &rec); err == nil && rec.Audit {
			out = append(out, rec)
		}
	}
	return out
}

func hasAudit(records []auditRecord, action, target, actorName string) bool {
	for _, rec := range records {
		if rec.Action == action && rec.Target == target && rec.Outcome == "succeeded" && (actorName == "" || rec.ActorName == actorName) {
			return true
		}
	}
	return false
}

func TestGateApproveAndDeny(t *testing.T) {
	f := newFixture(t)
	var auditBuf bytes.Buffer
	f.server.auditLog = newAuditLogger(&auditBuf)
	loaded := gatedFactory()
	f.server.factory = loaded
	f.server.engine.Factory = loaded

	// A job that does not wait has no gate, and approve and deny are FAILED_PRECONDITION on it.
	plain := f.run(t, "plain-job")
	if got := f.getJob(t, plain.Id); got.Gate != nil {
		t.Fatalf("expected non-gated job to have no gate, got %v", got.Gate)
	}
	if _, err := f.approveGate(t, plain.Id, "", f.token); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("approve of a working job: err = %v, want FAILED_PRECONDITION", err)
	}
	if _, err := f.denyGate(t, plain.Id, "", f.token); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("deny of a working job: err = %v, want FAILED_PRECONDITION", err)
	}
	if _, err := f.approveGate(t, "t_missing", "", f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("approve of a missing job: err = %v, want NOT_FOUND", err)
	}
	if _, err := f.denyGate(t, "t_missing", "", f.token); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("deny of a missing job: err = %v, want NOT_FOUND", err)
	}

	// Pause job1 at the gate and read it back.
	waiting1 := pauseJobAtGate(t, f, "gate-job-1", "# Spec\nBuild feature X")

	// GetJob exposes state WAITING and the gate.
	gotJob := f.getJob(t, waiting1.ID)
	if gotJob.State != jidokav1.JobState_JOB_STATE_WAITING || gotJob.Gate == nil {
		t.Fatalf("waiting job = %v", gotJob)
	}
	if gotJob.Gate.Step != "approve-spec" || gotJob.Gate.Message != "Build this spec?" || gotJob.Gate.Details != "# Spec\nBuild feature X" || gotJob.Gate.WaitingSince == nil || gotJob.Gate.TimeoutAt == nil {
		t.Fatalf("waiting job gate = %v", gotJob.Gate)
	}

	// ListJobs includes the state and the gate for the waiting job, and no gate for the other.
	foundWaiting := false
	for _, item := range f.jobList(t, &jidokav1.ListJobsRequest{}).Jobs {
		if item.Id == waiting1.ID {
			foundWaiting = true
			if item.State != jidokav1.JobState_JOB_STATE_WAITING || item.Gate.GetStep() != "approve-spec" || item.Gate.GetMessage() != "Build this spec?" {
				t.Fatalf("list job waiting item = %v", item)
			}
		}
		if item.Id == plain.Id && item.Gate != nil {
			t.Fatalf("list job plain item unexpectedly has gate: %v", item.Gate)
		}
	}
	if !foundWaiting {
		t.Fatalf("waiting job %s not found in ListJobs", waiting1.ID)
	}
	if list := f.jobList(t, &jidokav1.ListJobsRequest{States: []jidokav1.JobState{jidokav1.JobState_JOB_STATE_WAITING}}); len(list.Jobs) != 1 || list.Jobs[0].Id != waiting1.ID || list.Counts.Waiting != 1 || list.Counts.NeedsPerson != 1 {
		t.Fatalf("waiting list = %v", list)
	}

	// Malformed JSON is INVALID_ARGUMENT.
	resp, body := f.callRaw(t, http.MethodPost, "/api/jidoka.v1.JobService/ApproveGate", f.token, "application/json", []byte("{bad"))
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("malformed json = %d: %s, want 400", resp.StatusCode, body)
	}

	// Approve waiting1 with a reason that is trimmed and cut to 1 KiB on a character boundary.
	longReason := "  " + strings.Repeat("a", 1023) + "é overflow  "
	approved, err := f.approveGate(t, waiting1.ID, longReason, f.token)
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if approved.State != jidokav1.JobState_JOB_STATE_QUEUED || approved.Gate == nil || approved.Gate.Decision != jidokav1.GateDecision_GATE_DECISION_APPROVED || approved.Gate.DecidedBy != "runner-1" || approved.Gate.DecidedAt == nil {
		t.Fatalf("approved job = %v", approved)
	}
	if !utf8.ValidString(approved.Gate.Reason) || len(approved.Gate.Reason) > maxGateReasonBytes || approved.Gate.Reason != strings.Repeat("a", 1023) {
		t.Fatalf("capped reason = %q (len=%d, valid=%v)", approved.Gate.Reason, len(approved.Gate.Reason), utf8.ValidString(approved.Gate.Reason))
	}
	if approved.Gate.Step != "" || approved.Gate.Message != "" || approved.Gate.Details != "" || approved.Gate.WaitingSince != nil {
		t.Fatalf("expected active wait fields cleared after approve: %v", approved.Gate)
	}

	// The decision is visible on GetJob.
	approvedJob := f.getJob(t, waiting1.ID)
	if approvedJob.State != jidokav1.JobState_JOB_STATE_QUEUED || approvedJob.Gate.GetDecision() != jidokav1.GateDecision_GATE_DECISION_APPROVED || approvedJob.Gate.GetDecidedBy() != "runner-1" || approvedJob.Gate.GetDecidedAt() == nil {
		t.Fatalf("approved job view = %v", approvedJob)
	}

	// The resumed run picks up from "implement" with the saved checkpoint.
	if _, err := f.store.QueueRun(t.Context(), waiting1.ID, runnerv1.StepsHarness, nil); err != nil {
		t.Fatal(err)
	}
	resumed, err := f.server.engine.Assign(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || resumed == nil {
		t.Fatalf("resumed assign = %+v, err = %v", resumed, err)
	}
	if resumed.JobID != waiting1.ID || resumed.ResumeFromStep != "implement" || resumed.Checkpoint == nil || string(resumed.Checkpoint.Patch) != "spec-patch" {
		t.Fatalf("resumed run = %+v", resumed)
	}

	// A second approve of the approved job is FAILED_PRECONDITION.
	if _, err := f.approveGate(t, waiting1.ID, "", f.token); codeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("double approve: err = %v, want FAILED_PRECONDITION", err)
	}

	// Approve waiting2 with no reason.
	waiting2 := pauseJobAtGate(t, f, "gate-job-2", "spec 2")
	approved2, err := f.approveGate(t, waiting2.ID, "", f.token)
	if err != nil {
		t.Fatalf("approve with no reason: %v", err)
	}
	if approved2.State != jidokav1.JobState_JOB_STATE_QUEUED || approved2.Gate.GetDecision() != jidokav1.GateDecision_GATE_DECISION_APPROVED || approved2.Gate.GetReason() != "" {
		t.Fatalf("approved job2 = %v", approved2)
	}

	// Deny waiting3 with a reason.
	waiting3 := pauseJobAtGate(t, f, "gate-job-3", "spec 3")
	denied, err := f.denyGate(t, waiting3.ID, "  needs rework  ", f.token)
	if err != nil {
		t.Fatalf("deny: %v", err)
	}
	if denied.State != jidokav1.JobState_JOB_STATE_CANCELLED || denied.Gate.GetDecision() != jidokav1.GateDecision_GATE_DECISION_DENIED || denied.Gate.GetDecidedBy() != "runner-1" || denied.Gate.GetReason() != "needs rework" {
		t.Fatalf("denied job = %v", denied)
	}

	// Deny waiting4 with no reason.
	waiting4 := pauseJobAtGate(t, f, "gate-job-4", "spec 4")
	denied4, err := f.denyGate(t, waiting4.ID, "", f.token)
	if err != nil {
		t.Fatalf("deny with no reason: %v", err)
	}
	if denied4.State != jidokav1.JobState_JOB_STATE_CANCELLED || denied4.Gate.GetDecision() != jidokav1.GateDecision_GATE_DECISION_DENIED || denied4.Gate.GetReason() != "" {
		t.Fatalf("denied job4 = %v", denied4)
	}

	// GetJob keeps the denied decision.
	if got := f.getJob(t, waiting3.ID); got.Gate.GetDecision() != jidokav1.GateDecision_GATE_DECISION_DENIED || got.Gate.GetReason() != "needs rework" {
		t.Fatalf("denied detail = %v", got)
	}

	// Verify audit log entries for all four decisions.
	records := parseAuditRecords(t, auditBuf.String())
	for _, want := range []struct {
		action string
		target string
	}{
		{"gate.approved", waiting1.ID},
		{"gate.approved", waiting2.ID},
		{"gate.denied", waiting3.ID},
		{"gate.denied", waiting4.ID},
	} {
		if !hasAudit(records, want.action, want.target, "runner-1") {
			t.Fatalf("missing audit record %+v in %+v", want, records)
		}
	}
}

func TestGateRBACAndTokens(t *testing.T) {
	of := newOAuthFixture(t, "github:boss")
	loaded := gatedFactory()
	of.server.factory = loaded
	of.server.engine.Factory = loaded
	if err := of.server.factoryStore.AddProject(t.Context(), "owner/repo", "boss"); err != nil {
		t.Fatal(err)
	}

	of.gh.setIdentity(1, "boss", "Boss", "https://avatars.githubusercontent.com/u/1", []map[string]any{{"email": "boss@team.example", "primary": true, "verified": true}})
	_, adminCookie := of.doOAuthLogin(t, "/", nil)
	_, memberCookie := of.createUserWithSession(t, 2, "dev", "dev@team.example", identity.UserRoleMember)
	_, viewerCookie := of.createUserWithSession(t, 3, "obs", "obs@team.example", identity.UserRoleViewer)

	readTok, err := of.identity.CreateScopedToken(t.Context(), "ci-read", identity.RoleOperator, identity.ScopeRead)
	if err != nil {
		t.Fatal(err)
	}
	runTok, err := of.identity.CreateScopedToken(t.Context(), "ci-run", identity.RoleOperator, identity.ScopeRun)
	if err != nil {
		t.Fatal(err)
	}
	runnerTok, err := of.identity.CreateToken(t.Context(), "vm-runner", identity.RoleRunner)
	if err != nil {
		t.Fatal(err)
	}

	makeWaiting := func(key string) string {
		t.Helper()
		rec := of.doReq(http.MethodPost, "/api/jidoka.v1.JobService/CreateJob", nil, runTok, map[string]any{
			"key":        key,
			"pipeline":   "default",
			"repository": "owner/repo",
			"prompt":     "Gate RBAC test",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("run %s = %d: %s", key, rec.Code, rec.Body.String())
		}
		var created struct {
			Job struct {
				ID string `json:"id"`
			} `json:"job"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
			t.Fatal(err)
		}
		if _, err := of.store.QueueRun(t.Context(), created.Job.ID, runnerv1.StepsHarness, nil); err != nil {
			t.Fatal(err)
		}
		runReq, err := of.server.engine.Assign(t.Context(), "vm-runner", []string{runnerv1.StepsHarness}, nil, false)
		if err != nil || runReq == nil || runReq.JobID != created.Job.ID {
			t.Fatalf("assign = %+v (want ticket %s), err = %v", runReq, created.Job.ID, err)
		}
		if err := of.server.engine.Complete(t.Context(), runReq.RunID, runnerv1.Completion{
			State:       string(runs.Waiting),
			GateStep:    "approve-spec",
			GateDetails: "spec",
			Checkpoint:  &runnerv1.Checkpoint{FailedStep: "approve-spec", HeadSHA: "111", Patch: []byte("p")},
		}); err != nil {
			t.Fatal(err)
		}
		return created.Job.ID
	}

	// Forbidden callers get 403 (and unauthenticated gets 401) on both gate procedures.
	id := makeWaiting("rbac-forbidden")
	forbidden := map[string]string{"jobId": id}
	for _, path := range []string{"/api/jidoka.v1.JobService/ApproveGate", "/api/jidoka.v1.JobService/DenyGate"} {
		if code := of.doReq(http.MethodPost, path, nil, "", forbidden).Code; code != http.StatusUnauthorized {
			t.Fatalf("unauth %s = %d, want 401", path, code)
		}
		if code := of.doReq(http.MethodPost, path, viewerCookie, "", forbidden).Code; code != http.StatusForbidden {
			t.Fatalf("viewer %s = %d, want 403", path, code)
		}
		if code := of.doReq(http.MethodPost, path, nil, readTok, forbidden).Code; code != http.StatusForbidden {
			t.Fatalf("read token %s = %d, want 403", path, code)
		}
		if code := of.doReq(http.MethodPost, path, nil, runnerTok, forbidden).Code; code != http.StatusForbidden {
			t.Fatalf("runner token %s = %d, want 403", path, code)
		}
	}

	// Authorized callers (member, admin, run token) get 200 on both approve and deny.
	cases := []struct {
		name       string
		procedure  string
		cookie     *http.Cookie
		bearer     string
		wantAction string
		wantActor  string
	}{
		{"member approves", "ApproveGate", memberCookie, "", "gate.approved", "dev"},
		{"admin denies", "DenyGate", adminCookie, "", "gate.denied", "boss"},
		{"run token approves", "ApproveGate", nil, runTok, "gate.approved", "ci-run"},
		{"member denies", "DenyGate", memberCookie, "", "gate.denied", "dev"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			jobID := makeWaiting("rbac-" + tc.name)
			rec := of.doReq(http.MethodPost, "/api/jidoka.v1.JobService/"+tc.procedure, tc.cookie, tc.bearer, map[string]string{"jobId": jobID, "reason": "ok"})
			if rec.Code != http.StatusOK {
				t.Fatalf("%s = %d: %s, want 200", tc.name, rec.Code, rec.Body.String())
			}
			records := parseAuditRecords(t, of.logs.String())
			if !hasAudit(records, tc.wantAction, jobID, tc.wantActor) {
				t.Fatalf("missing audit %s for %s by %s in %+v", tc.wantAction, jobID, tc.wantActor, records)
			}
		})
	}
}

func TestGateApproveAfterReloadChanges(t *testing.T) {
	fakegh.Install(t, "jidoka-bot")
	dir := t.TempDir()
	factoryDir := filepath.Join(dir, "factory")
	pipelinesDir := filepath.Join(factoryDir, "presets")
	if err := os.MkdirAll(pipelinesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writePipeline := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(pipelinesDir, name+".yaml"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writePipeline("default", "description: Default\nsteps:\n  - name: work\n    run: true\n")
	writePipeline("feature", `description: Feature with gate
steps:
  - name: checkout
    run: true
  - name: spec
    run: true
  - name: approve-spec
    gate:
      message: Build this spec?
      timeout: 24h
  - name: implement
    run: true
`)
	cfgPath := filepath.Join(dir, "config.yaml")
	cfgYAML := "server:\n  listen: 127.0.0.1:0\n  factory: " + factoryDir + "\n  default_preset: default\ngithub:\n  handle: jidoka-bot\n  repositories:\n    - owner/repo\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := factory.Load(factoryDir)
	if err != nil {
		t.Fatal(err)
	}
	stores := openTestStores(t)
	store := stores.Jobs
	var auditBuf bytes.Buffer
	srv, err := New(cfg, stores, loaded, "v1.2.3", &auditBuf)
	if err != nil {
		t.Fatal(err)
	}
	token, err := stores.Identity.CreateToken(t.Context(), "admin", identity.RoleAll)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(srv.Handler())
	t.Cleanup(web.Close)
	f := &fixture{server: srv, store: store, identity: stores.Identity, fleet: stores.Fleet, http: web, token: token}

	pauseFeature := func(key string) jobstore.Job {
		t.Helper()
		request := promptJob(key)
		request.Pipeline = "feature"
		request.Work = &jidokav1.CreateJobRequest_Prompt{Prompt: "Build it"}
		response, err := f.createJob(t, f.token, request)
		if err != nil {
			t.Fatalf("run %s: %v", key, err)
		}
		created := response.Job
		if err := srv.engine.Tick(t.Context()); err != nil {
			t.Fatal(err)
		}
		runReq, err := srv.engine.Assign(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, nil, false)
		if err != nil || runReq == nil {
			t.Fatalf("assign = %+v, err = %v", runReq, err)
		}
		if err := srv.engine.Complete(t.Context(), runReq.RunID, runnerv1.Completion{
			State:       string(runs.Waiting),
			GateStep:    "approve-spec",
			GateDetails: "spec text",
			Checkpoint:  &runnerv1.Checkpoint{FailedStep: "approve-spec", HeadSHA: "abc", Patch: []byte("p")},
		}); err != nil {
			t.Fatal(err)
		}
		tk, err := store.Job(t.Context(), created.Id)
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}

	// Start three waiting jobs on pipeline "feature".
	tUpdated := pauseFeature("reload-updated")
	tDeletedStep := pauseFeature("reload-deleted-step")
	tDeletedPipeline := pauseFeature("reload-deleted-preset")

	// Reload 1: keep gate step "approve-spec", rename following step to "build".
	writePipeline("feature", `description: Feature with updated next step
steps:
  - name: checkout
    run: true
  - name: spec
    run: true
  - name: approve-spec
    gate:
      message: Build this spec?
      timeout: 24h
  - name: build
    run: true
`)
	if _, err := srv.Reload(t.Context()); err != nil {
		t.Fatalf("reload 1: %v", err)
	}
	if _, err := f.approveGate(t, tUpdated.ID, "go", f.token); err != nil {
		t.Fatalf("approve after next-step update: %v", err)
	}
	if err := srv.engine.Tick(t.Context()); err != nil {
		t.Fatal(err)
	}
	resumed, err := srv.engine.Assign(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, nil, false)
	if err != nil || resumed == nil {
		t.Fatalf("assign resumed = %+v, err = %v", resumed, err)
	}
	if resumed.ResumeFromStep != "build" {
		t.Fatalf("ResumeFromStep = %q, want build", resumed.ResumeFromStep)
	}

	// Reload 2: remove the gate step "approve-spec" from pipeline "feature".
	writePipeline("feature", `description: Feature without gate
steps:
  - name: checkout
    run: true
  - name: build
    run: true
`)
	if _, err := srv.Reload(t.Context()); err != nil {
		t.Fatalf("reload 2: %v", err)
	}
	if _, err := f.approveGate(t, tDeletedStep.ID, "", f.token); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "approve-spec") {
		t.Fatalf("approve after gate step removed: err = %v", err)
	}
	stillWaiting, err := store.Job(t.Context(), tDeletedStep.ID)
	if err != nil || stillWaiting.State != jobs.Waiting {
		t.Fatalf("ticket should stay waiting after failed approve: %+v, err=%v", stillWaiting, err)
	}
	if hasAudit(parseAuditRecords(t, auditBuf.String()), "gate.approved", tDeletedStep.ID, "") {
		t.Fatalf("failed approve should not emit gate.approved audit record")
	}
	// Deny still works even after gate step was removed.
	if _, err := f.denyGate(t, tDeletedStep.ID, "", f.token); err != nil {
		t.Fatalf("deny after gate step removed: %v", err)
	}

	// Reload 3: delete pipeline "feature" entirely.
	if err := os.Remove(filepath.Join(pipelinesDir, "feature.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Reload(t.Context()); err != nil {
		t.Fatalf("reload 3: %v", err)
	}
	if _, err := f.approveGate(t, tDeletedPipeline.ID, "", f.token); codeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "feature") {
		t.Fatalf("approve after preset removed: err = %v", err)
	}
	stillWaiting, err = store.Job(t.Context(), tDeletedPipeline.ID)
	if err != nil || stillWaiting.State != jobs.Waiting {
		t.Fatalf("ticket should stay waiting after missing-preset approve: %+v, err=%v", stillWaiting, err)
	}
}
