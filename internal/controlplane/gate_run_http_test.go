package controlplane_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/runs"
)

var gateDecisions = []struct {
	name, procedure, action string
	decide                  func(ctx context.Context, client *planetest.Client, job, run string) (*tsunev1.Job, error)
	leads                   tsunev1.JobState
}{
	{"approval", "ApproveGate", "gate.approved", func(ctx context.Context, client *planetest.Client, job, run string) (*tsunev1.Job, error) {
		answer, err := client.Jobs.ApproveGate(ctx, connect.NewRequest(&tsunev1.ApproveGateRequest{JobId: job, RunId: run}))
		if err != nil {
			return nil, err
		}
		return answer.Msg.Job, nil
	}, tsunev1.JobState_JOB_STATE_QUEUED},
	{"denial", "DenyGate", "gate.denied", func(ctx context.Context, client *planetest.Client, job, run string) (*tsunev1.Job, error) {
		answer, err := client.Jobs.DenyGate(ctx, connect.NewRequest(&tsunev1.DenyGateRequest{JobId: job, RunId: run}))
		if err != nil {
			return nil, err
		}
		return answer.Msg.Job, nil
	}, tsunev1.JobState_JOB_STATE_CANCELLED},
}

type gatedJobs struct {
	*planetest.Plane
	planetest.Team
	runner *planetest.Runner
}

func newGatedJobs(t *testing.T) gatedJobs {
	t.Helper()
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(factory.Pipeline{Name: "default", Steps: []runnerv1.Step{
		{Name: "spec", Run: "true"},
		{Name: "approve-spec", Gate: &runnerv1.Gate{Message: "Build this spec?"}},
		{Name: "implement", Run: "true"},
		{Name: "approve-prod", Gate: &runnerv1.Gate{Message: "Deploy to production?"}},
		{Name: "deploy", Run: "true"},
	}})})
	at := gatedJobs{p, p.NewTeam(t), p.NewRunner(t, "runner-1")}
	at.GitHub.SetPermission(2, "write")
	return at
}

func (at gatedJobs) pause(t *testing.T, job, gate string) (run string) {
	t.Helper()
	taken := at.runner.Next(t)
	if taken.JobID != job {
		t.Fatalf("run = %+v, want one of job %s", taken, job)
	}
	at.runner.Complete(t, taken.RunID, runnerv1.Completion{
		State: string(runs.Waiting), GateStep: gate, Checkpoint: &runnerv1.Checkpoint{FailedStep: gate, HeadSHA: "1111111", Patch: []byte("p")},
	})
	at.WaitForState(t, job, tsunev1.JobState_JOB_STATE_WAITING)
	return taken.RunID
}

func (at gatedJobs) atTheFirstGate(t *testing.T, key string) (job, run string) {
	t.Helper()
	job = at.StartJob(t, planetest.NewJob(key)).Id
	return job, at.pause(t, job, "approve-spec")
}

func (at gatedJobs) atTheSecondGate(t *testing.T, key string) (job, first, second string) {
	t.Helper()
	job, first = at.atTheFirstGate(t, key)
	planetest.Must(t, at.Operator.Jobs.ApproveGate, &tsunev1.ApproveGateRequest{JobId: job})
	return job, first, at.pause(t, job, "approve-prod")
}

func (at gatedJobs) stillWaitsAtProduction(t *testing.T, job string, count int) {
	t.Helper()
	got := at.Job(t, job)
	if got.Job.State != tsunev1.JobState_JOB_STATE_WAITING || got.Job.Gate.GetStep() != "approve-prod" || len(got.Runs) != count {
		t.Errorf("job = %s at gate %q with %d runs, want it still at approve-prod with %d runs", got.Job.State, got.Job.Gate.GetStep(), len(got.Runs), count)
	}
}

func TestADecisionOnAnEarlierGateDoesNotPassTheNextOne(t *testing.T) {
	for _, decision := range gateDecisions {
		t.Run(decision.name, func(t *testing.T) {
			at := newGatedJobs(t)
			job, first, second := at.atTheSecondGate(t, "two-gates")
			_, otherRun := at.atTheFirstGate(t, "other")
			for name, read := range map[string]string{
				"the run of the earlier gate": first, "the run of another job": otherRun, "a run that does not exist": strings.Repeat("a", len(second)),
				"text that is no ID": "'; DROP TABLE runs; --", "a space": " ", "a NUL": "\x00", "a long text": strings.Repeat("x", 100_000), "the job's ID": job,
			} {
				_, err := decision.decide(t.Context(), at.Member.Client, job, read)
				if planetest.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "since you read") {
					t.Errorf("%s: err = %v, want FAILED_PRECONDITION that says that the job ran again since you read its gate", name, err)
				}
			}
			at.stillWaitsAtProduction(t, job, 2)
			if audited(at.Plane, decision.action, job, "dev") {
				t.Errorf("the audit log has %s by dev, and no decision counted", decision.action)
			}

			decided, err := decision.decide(t.Context(), at.Member.Client, job, second)
			if err != nil || decided.State != decision.leads || decided.Gate.GetDecidedBy() != "dev" {
				t.Fatalf("the decision of someone who read the gate = %v, %v, want the job %s", decided, err, decision.leads)
			}
			if !audited(at.Plane, decision.action, job, "dev") {
				t.Errorf("no audit record %s by dev", decision.action)
			}
		})
	}
}

func TestADecisionThatNamesNoRunCountsAtTheGateWhereTheJobWaits(t *testing.T) {
	for _, decision := range gateDecisions {
		t.Run(decision.name, func(t *testing.T) {
			at := newGatedJobs(t)
			job, _, _ := at.atTheSecondGate(t, "no-run")
			answer := at.Member.Post(t, "/api/tsune.v1.JobService/"+decision.procedure, map[string]string{"jobId": job})
			if answer.Status != http.StatusOK {
				t.Fatalf("answer = %d: %s, want 200", answer.Status, answer.Body)
			}
			if got := at.Job(t, job).Job; got.State != decision.leads {
				t.Fatalf("job = %s, want %s", got.State, decision.leads)
			}
		})
	}
}

func TestEachWaitingJobNamesTheRunOfItsGate(t *testing.T) {
	at := newGatedJobs(t)
	first, firstRun := at.atTheFirstGate(t, "first")
	second, _, secondRun := at.atTheSecondGate(t, "second")
	working := at.StartJob(t, planetest.NewJob("working")).Id
	want := map[string]string{first: firstRun, second: secondRun, working: ""}

	check := func(t *testing.T, jobs []*tsunev1.Job) {
		t.Helper()
		if len(jobs) != len(want) {
			t.Fatalf("%d jobs, want %d", len(jobs), len(want))
		}
		for _, job := range jobs {
			if got := job.Gate.GetRunId(); got != want[job.Id] {
				t.Errorf("the gate of job %s names the run %q, want %q", job.Id, got, want[job.Id])
			}
		}
	}
	t.Run("list", func(t *testing.T) {
		check(t, planetest.Must(t, at.Member.Jobs.ListJobs, &tsunev1.ListJobsRequest{}).Jobs)
	})
	t.Run("board", func(t *testing.T) {
		check(t, planetest.Must(t, at.Member.Jobs.ListJobs, &tsunev1.ListJobsRequest{View: tsunev1.JobListView_JOB_LIST_VIEW_BOARD}).Jobs)
	})
	t.Run("each job", func(t *testing.T) {
		var jobs []*tsunev1.Job
		for id := range want {
			jobs = append(jobs, at.Job(t, id).Job)
		}
		check(t, jobs)
	})
	t.Run("the change of the gate", func(t *testing.T) {
		for _, id := range []string{first, second} {
			change := planetest.Must(t, at.Member.Jobs.GetGateChange, &tsunev1.GetGateChangeRequest{JobId: id})
			if gate := at.Job(t, id).Job.Gate; gate.GetRunId() != change.RunId {
				t.Errorf("the gate of job %s names the run %q, and its change names %q", id, gate.GetRunId(), change.RunId)
			}
		}
	})
	t.Run("after the decisions", func(t *testing.T) {
		planetest.Must(t, at.Member.Jobs.ApproveGate, &tsunev1.ApproveGateRequest{JobId: first})
		planetest.Must(t, at.Member.Jobs.DenyGate, &tsunev1.DenyGateRequest{JobId: second})
		want[first], want[second] = "", ""
		check(t, planetest.Must(t, at.Member.Jobs.ListJobs, &tsunev1.ListJobsRequest{}).Jobs)
	})
}

func TestADecisionAfterSomebodyElseDecidedIsRefused(t *testing.T) {
	for _, decision := range gateDecisions {
		t.Run(decision.name, func(t *testing.T) {
			at := newGatedJobs(t)
			job, run := at.atTheFirstGate(t, "decided")
			planetest.Must(t, at.Admin.Jobs.ApproveGate, &tsunev1.ApproveGateRequest{JobId: job, RunId: run})
			_, err := decision.decide(t.Context(), at.Member.Client, job, run)
			if planetest.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "not waiting at a gate") {
				t.Errorf("err = %v, want FAILED_PRECONDITION that says that the job is not waiting at a gate", err)
			}
			if gate := at.Job(t, job).Job.Gate; gate.GetDecision() != tsunev1.GateDecision_GATE_DECISION_APPROVED || gate.GetDecidedBy() != "boss" {
				t.Errorf("gate = %v, want the approval of boss", gate)
			}
		})
	}
}

func TestOneOfTwoDecisionsAtTheSameMomentCounts(t *testing.T) {
	at := newGatedJobs(t)
	job, run := at.atTheFirstGate(t, "at-once")
	errs := make([]error, len(gateDecisions))
	start := make(chan struct{})
	var asked sync.WaitGroup
	for i, decision := range gateDecisions {
		client := []*planetest.Client{at.Admin.Client, at.Member.Client}[i]
		asked.Go(func() {
			<-start
			_, errs[i] = decision.decide(t.Context(), client, job, run)
		})
	}
	close(start)
	asked.Wait()
	counted := 0
	for _, err := range errs {
		if err == nil {
			counted++
		} else if planetest.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("err = %v, want FAILED_PRECONDITION", err)
		}
	}
	if counted != 1 {
		t.Errorf("%d decisions counted, want 1", counted)
	}
}

func TestSomeoneWhoMayNotDecideLearnsNothingAboutTheRun(t *testing.T) {
	at := newGatedJobs(t)
	job, first, second := at.atTheSecondGate(t, "no-access")
	for _, permission := range []string{"read", "none"} {
		at.GitHub.SetPermission(2, permission)
		for _, decision := range gateDecisions {
			t.Run(decision.name+" with permission "+permission, func(t *testing.T) {
				answers := map[string]bool{}
				for _, run := range []string{second, first, "no-such-run", ""} {
					_, err := decision.decide(t.Context(), at.Member.Client, job, run)
					if code := planetest.CodeOf(err); code != connect.CodePermissionDenied && code != connect.CodeNotFound {
						t.Fatalf("run %q: err = %v, want no access", run, err)
					}
					answers[err.Error()] = true
				}
				if len(answers) != 1 {
					t.Errorf("answers = %v, want one answer for every run", answers)
				}
			})
		}
	}
	at.stillWaitsAtProduction(t, job, 2)
}
