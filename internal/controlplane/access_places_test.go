package controlplane_test

import (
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
	"github.com/LeonBerner/jidoka/internal/runs"
	"github.com/LeonBerner/jidoka/internal/ship"
)

const (
	elsewhere     = "forgejo.test"
	elsewhereRepo = elsewhere + "/owner/app"
)

type place struct {
	*planetest.Plane
	planetest.Team
	runner     *planetest.Runner
	repository string
	forgejo    *forgetest.Forge
	pull       *forgetest.Pull
}

func newPlace(t *testing.T, repository string) *place {
	t.Helper()
	at := &place{repository: repository, forgejo: forgetest.New()}
	at.Plane = planetest.Start(t, planetest.Options{
		Config: func(settings *config.Config) {
			settings.Forges = []config.Forge{{Host: elsewhere, Kind: config.ForgeKindForgejo, Handle: "jidoka", Repositories: []string{elsewhereRepo}, APIURL: "https://forgejo.test/api/v1", Token: "forgejo-token"}}
		},
		Forges: forge.Forges{elsewhere: at.forgejo},
		Factory: planetest.Pipelines(
			factory.Pipeline{Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "true"}}},
			factory.Pipeline{Name: "gated", SendBackTo: map[string]string{"approve-spec": "work"}, Steps: []runnerv1.Step{
				{Name: "work", Run: "true"},
				{Name: "approve-spec", Gate: &runnerv1.Gate{TimeoutMillis: 1000000, Message: "Review spec"}},
				{Name: "build", Run: "true"},
			}},
			factory.Pipeline{Name: "merging", MergeGateRun: "merge", Steps: []runnerv1.Step{{Name: "checkout", Run: "true"}, {Name: "build", Run: "true"}, {Name: "merge", Run: "jidoka merge"}}},
		),
	})
	at.Team = at.NewTeam(t)
	at.runner = at.NewRunner(t, "runner-1")
	return at
}

func (at *place) start(t *testing.T, key, pipeline string) *jidokav1.Job {
	t.Helper()
	request := planetest.NewJob(key)
	request.Repository, request.Pipeline = at.repository, pipeline
	return at.StartJob(t, request)
}

func (at *place) running(t *testing.T) (job *jidokav1.Job, runID string) {
	t.Helper()
	job = at.start(t, "running", "default")
	return job, at.runner.Next(t).RunID
}

func (at *place) failed(t *testing.T) (job *jidokav1.Job, runID string) {
	t.Helper()
	job, runID = at.running(t)
	at.runner.Complete(t, runID, runnerv1.Completion{State: string(runs.Failed), FailedStep: "work", Error: "it broke", Patch: []byte("diff")})
	return job, runID
}

func (at *place) waiting(t *testing.T) *jidokav1.Job {
	t.Helper()
	job := at.start(t, "waiting", "gated")
	at.runner.Complete(t, at.runner.Next(t).RunID, runnerv1.Completion{
		State: string(runs.Waiting), GateStep: "approve-spec", GateDetails: "spec",
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve-spec", HeadSHA: "111", Patch: []byte("p")},
	})
	return job
}

func (at *place) changed(t *testing.T, merged bool) *jidokav1.Job {
	t.Helper()
	job := at.start(t, "changed", "default")
	if merged {
		at.setPR(job, forge.PR{Number: 7, Merged: true, MergeSHA: strings.Repeat("a", 40), ChangedAt: time.Now()})
	}
	at.runner.Complete(t, at.runner.Next(t).RunID, runnerv1.Completion{
		State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."}, Tokens: new(int64(700)),
		Change: &runnerv1.Change{BaseSHA: strings.Repeat("f", 40), Files: 2, Additions: 30, Deletions: 5},
	})
	return at.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_DONE).Job
}

func (at *place) heldByItsMergeGate(t *testing.T) *jidokav1.Job {
	t.Helper()
	job := at.start(t, "held", "merging")
	at.setPR(job, forge.PR{Number: 7})
	report := func(summary string) *runnerv1.Report {
		return &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: summary}
	}
	at.runner.Complete(t, at.runner.Next(t).RunID, runnerv1.Completion{State: string(runs.Succeeded), Report: report("Opened PR #7.")})
	judged := at.runner.Next(t)
	if judged.HeadSHA == "" {
		t.Fatalf("run = %+v, want the merge gate's", judged)
	}
	at.runner.Complete(t, judged.RunID, runnerv1.Completion{State: string(runs.Succeeded), Report: report("Held for a person."), Ship: &runnerv1.Ship{
		Verdict: ship.Accepted, MergeGateDecision: "human_review", MergeGateRisk: "high", MergeGateReason: "Drops a column.", Head: judged.HeadSHA,
	}})
	return at.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_PR_READY).Job
}

func (at *place) setPR(job *jidokav1.Job, pr forge.PR) {
	branch := "jidoka/" + job.Id
	if at.repository == planetest.Repository {
		state := "OPEN"
		if pr.Merged {
			state = "MERGED"
		}
		at.GitHub.SetBranchPR(branch, pr.Number, state, false)
		return
	}
	at.forgejo.SetPR(at.repository, branch, &pr)
	at.pull = &forgetest.Pull{PR: forge.PullRequest{Number: pr.Number, HeadSHA: "abc123", State: forge.PROpen, MergeState: forge.MergeReady}, MergeSHA: pr.MergeSHA}
	if pr.Merged {
		at.pull.PR.State = forge.PRMerged
	}
	at.forgejo.SetPull(at.repository, at.pull)
}

func (at *place) spec(prompt string) *jidokav1.AutomationSpec {
	return &jidokav1.AutomationSpec{Repository: at.repository, Pipeline: "default", Prompt: prompt}
}

func (at *place) saveAutomation(t *testing.T) {
	t.Helper()
	planetest.Must(t, at.Operator.Automations.CreateAutomation, &jidokav1.CreateAutomationRequest{Name: "nightly", Spec: at.spec("Look")})
}

func (at *place) eval(t *testing.T, job *jidokav1.Job, description string) string {
	t.Helper()
	return planetest.Must(t, at.Operator.Evals.StartEval, &jidokav1.StartEvalRequest{
		FactoryFiles: map[string]string{"pipelines/default.yaml": "description: " + description + "\nsteps:\n  - name: work\n    run: candidate.sh\n"},
		JobIds:       []string{job.Id},
	}).Eval
}

func (at *place) countJobs(t *testing.T) int {
	t.Helper()
	return len(planetest.Must(t, at.Operator.Jobs.ListJobs, &jidokav1.ListJobsRequest{}).Jobs)
}

func (at *place) merges() int {
	merged := len(at.GitHub.Merged())
	if at.pull != nil {
		merged += len(at.pull.Merged)
	}
	return merged
}
