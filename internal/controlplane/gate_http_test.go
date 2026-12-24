package controlplane_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func gated() factory.Pipeline {
	return factory.Pipeline{
		Name:       "default",
		SendBackTo: map[string]string{"approve-spec": "spec"},
		Steps: []runnerv1.Step{
			{Name: "checkout", Run: "true"},
			{Name: "spec", Run: "true"},
			{Name: "approve-spec", Gate: &runnerv1.Gate{Message: "Build this spec?", Details: "spec.md", TimeoutMillis: (24 * time.Hour).Milliseconds()}},
			{Name: "implement", Run: "true"},
			{Name: "publish", Run: "true"},
		},
	}
}

func pausedAtTheSpec(details string) runnerv1.Completion {
	return runnerv1.Completion{
		State: string(runs.Waiting), GateStep: "approve-spec", GateDetails: details,
		Checkpoint: &runnerv1.Checkpoint{
			FailedStep: "approve-spec", HeadSHA: "1111111", BaseRef: "origin/main", BaseSHA: "0000000",
			Patch: []byte("spec-patch"), ControlFiles: map[string]string{"spec.md": details},
		},
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "step", State: "succeeded"},
			{Name: "spec", Kind: "step", State: "succeeded"},
			{Name: "approve-spec", Kind: "gate", State: runnerv1.StageWaiting},
			{Name: "implement", Kind: "step", State: runnerv1.StageSkipped},
			{Name: "publish", Kind: "step", State: runnerv1.StageSkipped},
		},
	}
}

func waitsAtTheSpec(t *testing.T, p *planetest.Plane, runner *planetest.Runner, request *jidokav1.CreateJobRequest, details string) string {
	t.Helper()
	job := p.StartJob(t, request)
	run := runner.Next(t)
	if run.JobID != job.Id {
		t.Fatalf("run = %+v, want one of job %s", run, job.Id)
	}
	runner.Complete(t, run.RunID, pausedAtTheSpec(details))
	return p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_WAITING).Job.Id
}

func audited(p *planetest.Plane, action, target, actor string) bool {
	return slices.ContainsFunc(p.Log.Audit(action), func(record planetest.AuditRecord) bool {
		return record.Target == target && record.Outcome == "succeeded" && record.ActorName == actor
	})
}

func TestGateApproveAndDeny(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated())})
	runner, jobs := p.NewRunner(t, "runner-1"), p.Operator.Jobs
	approve := func(id, reason string) (*jidokav1.ApproveGateResponse, error) {
		return planetest.Call(t, jobs.ApproveGate, &jidokav1.ApproveGateRequest{JobId: id, Reason: reason})
	}
	deny := func(id, reason string) (*jidokav1.DenyGateResponse, error) {
		return planetest.Call(t, jobs.DenyGate, &jidokav1.DenyGateRequest{JobId: id, Reason: reason})
	}

	plain := p.StartJob(t, planetest.NewJob("plain-job"))
	if got := p.Job(t, plain.Id).Job; got.Gate != nil {
		t.Fatalf("expected non-gated job to have no gate, got %v", got.Gate)
	}
	if _, err := approve(plain.Id, ""); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("approve of a working job: err = %v, want FAILED_PRECONDITION", err)
	}
	if _, err := deny(plain.Id, ""); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("deny of a working job: err = %v, want FAILED_PRECONDITION", err)
	}
	if _, err := approve("j_missing", ""); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("approve of a missing job: err = %v, want NOT_FOUND", err)
	}
	if _, err := deny("j_missing", ""); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("deny of a missing job: err = %v, want NOT_FOUND", err)
	}
	if run := runner.Next(t); run.JobID != plain.Id {
		t.Fatalf("run = %+v, want one of job %s", run, plain.Id)
	}

	waiting1 := waitsAtTheSpec(t, p, runner, planetest.NewJob("gate-job-1"), "# Spec\nBuild feature X")
	gate := p.Job(t, waiting1).Job.GetGate()
	if gate.GetStep() != "approve-spec" || gate.Message != "Build this spec?" || gate.Details != "# Spec\nBuild feature X" || gate.WaitingSince == nil || gate.TimeoutAt == nil {
		t.Fatalf("waiting job gate = %v", gate)
	}

	foundWaiting := false
	for _, item := range planetest.Must(t, jobs.ListJobs, &jidokav1.ListJobsRequest{}).Jobs {
		if item.Id == waiting1 {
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
		t.Fatalf("waiting job %s not found in ListJobs", waiting1)
	}
	if list := planetest.Must(t, jobs.ListJobs, &jidokav1.ListJobsRequest{States: []jidokav1.JobState{jidokav1.JobState_JOB_STATE_WAITING}}); len(list.Jobs) != 1 || list.Jobs[0].Id != waiting1 || list.Counts.Waiting != 1 || list.Counts.NeedsPerson != 1 {
		t.Fatalf("waiting list = %v", list)
	}

	if answer := p.Operator.Post(t, "/api/jidoka.v1.JobService/ApproveGate", []byte("{bad")); answer.Status != http.StatusBadRequest {
		t.Fatalf("malformed json = %d: %s, want 400", answer.Status, answer.Body)
	}

	approved, err := approve(waiting1, "  "+strings.Repeat("a", 1023)+"é overflow  ")
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	decided := approved.Job.GetGate()
	if approved.Job.State != jidokav1.JobState_JOB_STATE_QUEUED || decided.GetDecision() != jidokav1.GateDecision_GATE_DECISION_APPROVED || decided.DecidedBy != planetest.OperatorName || decided.DecidedAt == nil {
		t.Fatalf("approved job = %v", approved.Job)
	}
	if !utf8.ValidString(decided.Reason) || decided.Reason != strings.Repeat("a", 1023) {
		t.Fatalf("capped reason = %q (len=%d, valid=%v)", decided.Reason, len(decided.Reason), utf8.ValidString(decided.Reason))
	}
	if decided.Step != "" || decided.Message != "" || decided.Details != "" || decided.WaitingSince != nil {
		t.Fatalf("expected active wait fields cleared after approve: %v", decided)
	}
	if page := p.Job(t, waiting1).Job; page.State != jidokav1.JobState_JOB_STATE_QUEUED || page.Gate.GetDecision() != jidokav1.GateDecision_GATE_DECISION_APPROVED || page.Gate.GetDecidedBy() != planetest.OperatorName || page.Gate.GetDecidedAt() == nil {
		t.Fatalf("approved job view = %v", page)
	}

	if resumed := runner.Next(t); resumed.JobID != waiting1 || resumed.ResumeFromStep != "implement" || resumed.Checkpoint == nil || string(resumed.Checkpoint.Patch) != "spec-patch" {
		t.Fatalf("resumed run = %+v", resumed)
	}
	if _, err := approve(waiting1, ""); planetest.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("double approve: err = %v, want FAILED_PRECONDITION", err)
	}

	waiting2 := waitsAtTheSpec(t, p, runner, planetest.NewJob("gate-job-2"), "spec 2")
	if approved, err := approve(waiting2, ""); err != nil || approved.Job.State != jidokav1.JobState_JOB_STATE_QUEUED || approved.Job.Gate.GetDecision() != jidokav1.GateDecision_GATE_DECISION_APPROVED || approved.Job.Gate.GetReason() != "" {
		t.Fatalf("approve with no reason = %v, %v", approved, err)
	}
	if resumed := runner.Next(t); resumed.JobID != waiting2 {
		t.Fatalf("run = %+v, want one of job %s", resumed, waiting2)
	}

	waiting3 := waitsAtTheSpec(t, p, runner, planetest.NewJob("gate-job-3"), "spec 3")
	if denied, err := deny(waiting3, "  needs rework  "); err != nil || denied.Job.State != jidokav1.JobState_JOB_STATE_CANCELLED || denied.Job.Gate.GetDecision() != jidokav1.GateDecision_GATE_DECISION_DENIED || denied.Job.Gate.GetDecidedBy() != planetest.OperatorName || denied.Job.Gate.GetReason() != "needs rework" {
		t.Fatalf("denied = %v, %v", denied, err)
	}
	waiting4 := waitsAtTheSpec(t, p, runner, planetest.NewJob("gate-job-4"), "spec 4")
	if denied, err := deny(waiting4, ""); err != nil || denied.Job.State != jidokav1.JobState_JOB_STATE_CANCELLED || denied.Job.Gate.GetDecision() != jidokav1.GateDecision_GATE_DECISION_DENIED || denied.Job.Gate.GetReason() != "" {
		t.Fatalf("deny with no reason = %v, %v", denied, err)
	}
	if page := p.Job(t, waiting3).Job; page.Gate.GetDecision() != jidokav1.GateDecision_GATE_DECISION_DENIED || page.Gate.GetReason() != "needs rework" {
		t.Fatalf("denied detail = %v", page)
	}

	for id, action := range map[string]string{waiting1: "gate.approved", waiting2: "gate.approved", waiting3: "gate.denied", waiting4: "gate.denied"} {
		if !audited(p, action, id, planetest.OperatorName) {
			t.Fatalf("no audit record %s of %s in %+v", action, id, p.Log.Audit(action))
		}
	}
}

func TestAGateDecisionIsAuditedAsWhoeverMadeIt(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(gated())})
	team, runner := p.NewTeam(t), p.NewRunner(t, "runner-1")
	host := p.HostToken(t, "ci-run", identity.ScopeRun)
	p.GitHub.SetPermission(2, "write")
	for _, test := range []struct {
		name, procedure string
		by              *planetest.Client
		action, actor   string
	}{
		{"member approves", "ApproveGate", team.Member.Client, "gate.approved", "dev"},
		{"admin denies", "DenyGate", team.Admin.Client, "gate.denied", "boss"},
		{"run token approves", "ApproveGate", host, "gate.approved", "ci-run"},
		{"member denies", "DenyGate", team.Member.Client, "gate.denied", "dev"},
	} {
		t.Run(test.name, func(t *testing.T) {
			job := waitsAtTheSpec(t, p, runner, planetest.NewJob(test.name), "spec")
			answer := test.by.Post(t, "/api/jidoka.v1.JobService/"+test.procedure, map[string]string{"jobId": job, "reason": "ok"})
			if answer.Status != http.StatusOK {
				t.Fatalf("answer = %d: %s, want 200", answer.Status, answer.Body)
			}
			if !audited(p, test.action, job, test.actor) {
				t.Fatalf("no audit record %s of %s by %s in %+v", test.action, job, test.actor, p.Log.Audit(test.action))
			}
			if test.procedure == "ApproveGate" {
				runner.Next(t)
			}
		})
	}
}

func TestGateApproveAfterReloadChanges(t *testing.T) {
	const checkoutAndSpec = "steps:\n  - name: checkout\n    run: true\n  - name: spec\n    run: true\n"
	const gate = "  - name: approve-spec\n    gate:\n      message: Build this spec?\n      timeout: 24h\n"
	files := newFactoryFiles(t)
	files.write(t, "pipelines/feature.yaml", "description: Feature with gate\n"+checkoutAndSpec+gate+"  - name: implement\n    run: true\n")
	p := files.start(t, planetest.Options{})
	runner, jobs := p.NewRunner(t, "runner-1"), p.Operator.Jobs
	pause := func(key string) string {
		t.Helper()
		request := planetest.NewJob(key)
		request.Pipeline = "feature"
		return waitsAtTheSpec(t, p, runner, request, "spec text")
	}
	reload := func() {
		t.Helper()
		planetest.Must(t, p.Operator.Pipelines.Reload, &jidokav1.ReloadRequest{})
	}
	refusesToApprove := func(id, says string) {
		t.Helper()
		if _, err := planetest.Call(t, jobs.ApproveGate, &jidokav1.ApproveGateRequest{JobId: id}); planetest.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), says) {
			t.Fatalf("approve = %v, want FAILED_PRECONDITION with %q", err, says)
		}
		if state := p.Job(t, id).Job.State; state != jidokav1.JobState_JOB_STATE_WAITING {
			t.Fatalf("job = %s after a refused approval, want it to wait still", state)
		}
		if audited(p, "gate.approved", id, planetest.OperatorName) {
			t.Fatal("a refused approval is audited as an approval")
		}
	}
	updated, noStep, noPipeline := pause("reload-updated"), pause("reload-deleted-step"), pause("reload-deleted-pipeline")

	files.write(t, "pipelines/feature.yaml", "description: Feature with updated next step\n"+checkoutAndSpec+gate+"  - name: build\n    run: true\n")
	reload()
	planetest.Must(t, jobs.ApproveGate, &jidokav1.ApproveGateRequest{JobId: updated, Reason: "go"})
	if resumed := runner.Next(t); resumed.JobID != updated || resumed.ResumeFromStep != "build" {
		t.Fatalf("run = %+v, want job %s to go on from build", resumed, updated)
	}

	files.write(t, "pipelines/feature.yaml", "description: Feature without gate\nsteps:\n  - name: checkout\n    run: true\n  - name: build\n    run: true\n")
	reload()
	refusesToApprove(noStep, "approve-spec")
	planetest.Must(t, jobs.DenyGate, &jidokav1.DenyGateRequest{JobId: noStep})

	files.remove(t, "pipelines/feature.yaml")
	reload()
	refusesToApprove(noPipeline, "feature")
}

func TestListPipelinesIncludesGateOnStep(t *testing.T) {
	loaded := planetest.Steps(
		runnerv1.Step{Name: "checkout", Run: "checkout.sh"},
		runnerv1.Step{Name: "approve-prod", Gate: &runnerv1.Gate{Message: "Promote to production?", TimeoutMillis: (24 * time.Hour).Milliseconds(), Details: "smoke.md"}},
		runnerv1.Step{Name: "deploy-prod", Run: "deploy.sh prod"},
	)
	p := planetest.Start(t, planetest.Options{Factory: loaded})
	pipelines := planetest.Must(t, p.Operator.Pipelines.ListPipelines, &jidokav1.ListPipelinesRequest{}).Pipelines
	if len(pipelines) != 1 || len(pipelines[0].Steps) != 3 {
		t.Fatalf("pipelines = %v", pipelines)
	}
	step := pipelines[0].Steps[1]
	if step.Name != "approve-prod" || step.Run != "" || step.Gate == nil {
		t.Fatalf("step = %v", step)
	}
	if step.Gate.Message != "Promote to production?" || step.Gate.Timeout.AsDuration() != 24*time.Hour || step.Gate.Details != "smoke.md" {
		t.Fatalf("gate = %v", step.Gate)
	}
}
