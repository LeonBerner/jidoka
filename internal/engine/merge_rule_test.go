package engine

import (
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// The merge rule through the control plane. Each case runs one job on a fresh
// engine: its runs end through Complete and its looks go through lookAt, so a
// hand-off meets the job store, the factory and the live settings as it does
// in production.

const stewardRule = "PR Steward never overwrites a commit a person pushed"

// approved hands over head with an accepted review and a low-risk merge gate.
func approved(head string) *runnerv1.Ship {
	return &runnerv1.Ship{Verdict: ship.Accepted, Head: head, MergeGateDecision: ship.GateApprove, MergeGateRisk: ship.RiskLow, MergeGateReason: "judged the diff"}
}

// toMergeGateRun runs a new job until its merge gate run has a runner. The run
// before it opened pull request #42 at sha1.
func toMergeGateRun(t *testing.T, e *Engine) (*forgetest.Pull, jobstore.Job, *runnerv1.RunRequest) {
	t.Helper()
	pull := judgedPull(e)
	job := newJob(t, e, "api")
	opened(t, e, assignRun(t, e))
	gate := assignRun(t, e)
	if gate.HeadSHA != "sha1" {
		t.Fatalf("run %s is not the merge gate run of sha1: %+v", gate.RunID, gate)
	}
	return pull, job, gate
}

// end ends run as a run that reports handing its pull request over as report.
func end(t *testing.T, e *Engine, run *runnerv1.RunRequest, report *runnerv1.Ship) {
	t.Helper()
	completion := succeed(runnerv1.OutcomeNoChange, "Left a pull request.")
	completion.Ship = report
	if err := e.Complete(t.Context(), run.RunID, completion); err != nil {
		t.Fatal(err)
	}
}

// witnesses are paths a test must reach, so a property cannot hold because the
// test never reached what it constrains.
type witnesses map[string]bool

func (w witnesses) see(name string, reached bool) {
	w[name] = w[name] || reached
}

func (w witnesses) require(t *testing.T, property string) {
	t.Helper()
	for name, reached := range w {
		if !reached {
			t.Errorf("%s: no case reached %s, so the test proves nothing about it", property, name)
		}
	}
}

func TestMergeRuleNeverStewardsACommitAPersonPushed(t *testing.T) {
	// How the merge gate run, given sha1, reports the head the forge showed
	// its merge step.
	reports := []struct {
		name string
		of   func(head string) *runnerv1.Ship
	}{
		{"as jidoka merge does", func(head string) *runnerv1.Ship {
			report := approved(head)
			if head != "sha1" {
				report.Hold = ship.ErrHeadMoved.Error()
			}
			return report
		}},
		{"with no hold", approved},
		{"with no head", func(string) *runnerv1.Ship { return approved("") }},
	}
	found := witnesses{
		"a fix run queued at the head the merge gate run judged":   false,
		"a commit a person pushed during the merge gate run, left": false,
		"a commit a person pushed after the hand-off, left":        false,
		"a conflict on a commit a person pushed, left for them":    false,
		"a fix run queued while auto-merge was off at the look":    false,
	}
	for _, report := range reports {
		for _, atMerge := range []string{"sha1", "sha2"} {
			for _, atLook := range []string{atMerge, "sha3"} {
				for _, conflict := range []bool{false, true} {
					for _, autoMerge := range []bool{true, false} {
						e := newMergingEngine(t)
						e.AutoMerge, e.StewardRetries = true, 1
						pull, job, gate := toMergeGateRun(t, e)
						pull.PR.HeadSHA = atMerge
						end(t, e, gate, report.of(atMerge))
						pull.PR.HeadSHA = atLook
						problem := "a failed check"
						if conflict {
							problem, pull.PR.MergeState = "a conflict", forge.MergeConflicting
						} else {
							pull.Checks = []forge.Check{{Name: "test", State: forge.CheckFail}}
						}
						e.AutoMerge = autoMerge
						checkPRs(t, e)
						got := jobOf(t, e, job.ID)
						requeued := got.State == jobs.Working && got.Retried[jobs.ChecksFailed] == 1
						if requeued && atLook != "sha1" {
							t.Fatalf("%s: broken: PR Steward queued a fix run on %s, a commit a person pushed: the merge gate run judged sha1, its merge step saw %s and reported it %s, and the look at %s found %s with auto-merge %t",
								stewardRule, atLook, atMerge, report.name, atLook, problem, autoMerge)
						}
						found.see("a fix run queued at the head the merge gate run judged", requeued)
						found.see("a commit a person pushed during the merge gate run, left", atMerge == "sha2" && atLook == "sha2" && !requeued)
						found.see("a commit a person pushed after the hand-off, left", atLook == "sha3" && !requeued)
						found.see("a conflict on a commit a person pushed, left for them", conflict && atLook != "sha1" && !requeued)
						found.see("a fix run queued while auto-merge was off at the look", requeued && !autoMerge)
					}
				}
			}
		}
	}
	found.require(t, stewardRule)
}
