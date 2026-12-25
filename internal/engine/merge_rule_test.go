package engine_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

// .jidoka/verify/merge-rule/SKILL.md states the properties that these tests check.

const (
	mergeRule     = "a merge needs auto-merge, a low-risk gate and passing checks at the head"
	mergeGateRule = "only a merge gate run hands a pull request over"
	stewardRule   = "PR Steward never overwrites a commit a person pushed"
)

func approved(head string) *runnerv1.Ship {
	return &runnerv1.Ship{Verdict: runnerv1.ReviewAccepted, Head: head, MergeGateDecision: contract.GateApprove, MergeGateRisk: contract.RiskLow, MergeGateReason: "judged the diff"}
}

func toMergeGateRun(t *testing.T, e *engine.Engine) (*forgetest.Pull, jobstore.Job, *runnerv1.RunRequest) {
	t.Helper()
	pull, gate := toMergeGateRunOf(t, e, jobstore.NewJob{})
	return pull, jobOf(t, e, gate.JobID), gate
}

func toMergeGateRunOf(t *testing.T, e *engine.Engine, job jobstore.NewJob) (*forgetest.Pull, *runnerv1.RunRequest) {
	t.Helper()
	pull := judgedPull(e)
	newJob(t, e, job)
	opened(t, e, assignRun(t, e))
	gate := assignRun(t, e)
	if gate.HeadSHA != "sha1" {
		t.Fatalf("run %s is not the merge gate run of sha1: %+v", gate.RunID, gate)
	}
	return pull, gate
}

func end(t *testing.T, e *engine.Engine, run *runnerv1.RunRequest, report *runnerv1.Ship) {
	t.Helper()
	completion := succeed(runnerv1.OutcomeNoChange, "Left a pull request.")
	completion.Ship = report
	complete(t, e, run.RunID, completion)
}

func watchOf(t *testing.T, e *engine.Engine, id string) (ship.Watch, bool) {
	t.Helper()
	var watch ship.Watch
	shipping := jobOf(t, e, id).Shipping
	if shipping == "" {
		return watch, false
	}
	if err := json.Unmarshal([]byte(shipping), &watch); err != nil {
		t.Fatal(err)
	}
	return watch, true
}

func hasMergeStep(run *runnerv1.RunRequest) bool {
	return slices.ContainsFunc(run.Steps, func(step runnerv1.Step) bool {
		_, ok := contract.ParseMergeStep(step.Run)
		return ok
	})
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

type runKind struct {
	name  string
	start func(*testing.T, *engine.Engine) (*forgetest.Pull, jobstore.Job, *runnerv1.RunRequest)
}

var (
	firstRun = runKind{"the run that opened the pull request", func(t *testing.T, e *engine.Engine) (*forgetest.Pull, jobstore.Job, *runnerv1.RunRequest) {
		pull := judgedPull(e)
		job := newJob(t, e, jobstore.NewJob{})
		return pull, job, assignRun(t, e)
	}}
	mergeGateRun = runKind{"the merge gate run", toMergeGateRun}
	stewardRun   = runKind{"PR Steward's fix run", func(t *testing.T, e *engine.Engine) (*forgetest.Pull, jobstore.Job, *runnerv1.RunRequest) {
		pull, job, gate := toMergeGateRun(t, e)
		end(t, e, gate, approved("sha1"))
		pull.Checks = []forge.Check{{Name: "test", State: forge.CheckFail}}
		checkPRs(t, e)
		if got := jobOf(t, e, job.ID); got.State != jobs.Working || got.Retried[jobs.ChecksFailed] != 1 {
			t.Fatalf("job = %+v, want PR Steward's fix run queued", got)
		}
		return pull, job, assignRun(t, e)
	}}
)

func TestMergeRuleOnlyAMergeGateRunHandsAPullRequestOver(t *testing.T) {
	mergeStepAlone := testPipeline()
	mergeStepAlone.Steps = append(mergeStepAlone.Steps, runnerv1.Step{Name: "merge", Run: "jidoka merge"})
	pipelines := []struct {
		name     string
		pipeline factory.Pipeline
		kinds    []runKind
	}{
		{"a pipeline with a merge gate run", mergingPipeline(), []runKind{firstRun, mergeGateRun, stewardRun}},
		{"a pipeline with no merge step", testPipeline(), []runKind{firstRun}},
		{"a pipeline with a merge step and no merge gate run, which the factory refuses at load", mergeStepAlone, []runKind{firstRun}},
	}
	reports := []*runnerv1.Ship{nil, approved("sha1"), approved("sha2"), approved("")}
	found := witnesses{
		"a merge gate run's hand-off that started a wait to merge": false,
		"a hand-off from a run that is not the merge gate run":     false,
		"such a hand-off whose job then waited for a person":       false,
		"a hand-off of another head, held":                         false,
		"a hand-off of no head, held":                              false,
	}
	for _, p := range pipelines {
		for _, kind := range p.kinds {
			for _, report := range reports {
				for _, head := range []string{"sha1", "sha2", ""} {
					e := newEngine(t)
					factoryOf(e).Pipelines["default"] = p.pipeline
					setAutoMerge(e, "owner/repo", true)
					setStewardRetries(e, 1)
					pull, job, run := kind.start(t, e)
					pull.PR.HeadSHA = head
					end(t, e, run, report)
					name := fmt.Sprintf("in %s, %s, given head %q, ended at forge head %q handing over %+v", p.name, kind.name, run.HeadSHA, head, report)
					watch, started := watchOf(t, e, job.ID)
					if want := run.HeadSHA != "" && report != nil; started != want {
						t.Fatalf("%s: broken: %s started a wait to merge: %t, want %t", mergeGateRule, name, started, want)
					}
					if p.pipeline.MergeGateRun != "" && hasMergeStep(run) != (run.HeadSHA != "") {
						t.Fatalf("%s: broken: %s carries the steps %s", mergeGateRule, name, stepList(run))
					}
					if started && report.Head != run.HeadSHA && watch.Hold == "" {
						t.Fatalf("%s: broken: %s was not held, though it names another head than the run judged", mergeGateRule, name)
					}
					notMergeGateRun := report != nil && run.HeadSHA == ""
					found.see("a merge gate run's hand-off that started a wait to merge", started && watch.Hold == "")
					found.see("a hand-off from a run that is not the merge gate run", notMergeGateRun)
					found.see("such a hand-off whose job then waited for a person", notMergeGateRun && jobOf(t, e, job.ID).State == jobs.PRReady)
					found.see("a hand-off of another head, held", started && report.Head == "sha2" && watch.Hold == ship.ErrHeadMoved.Error())
					found.see("a hand-off of no head, held", started && report.Head == "" && watch.Hold == ship.ErrNoHead.Error())
					if started && watch.Hold != "" {
						if checkPRs(t, e); len(pull.Merged) != 0 {
							t.Fatalf("%s: broken: %s merged %v, though its hand-off was held", mergeGateRule, name, pull.Merged)
						}
					}
				}
			}
		}
	}
	found.require(t, mergeGateRule)
}

func TestMergeRuleNeverStewardsACommitAPersonPushed(t *testing.T) {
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
						setAutoMerge(e, "owner/repo", true)
						setStewardRetries(e, 1)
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
						setAutoMerge(e, "owner/repo", autoMerge)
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

func TestMergeRuleTheControlPlaneMergesByItsOwnRules(t *testing.T) {
	steps := []string{
		"jidoka merge",
		"jidoka merge --without-review",
		"jidoka merge --require-gate",
		"jidoka merge --without-review --require-gate",
		"JIDOKA_AUTO_MERGE=false jidoka merge --without-review --require-gate",
	}
	reports := []struct {
		name   string
		report runnerv1.Ship
	}{
		{"an accepted review and a low-risk merge gate", *approved("sha1")},
		{"an accepted review and no merge gate", runnerv1.Ship{Verdict: runnerv1.ReviewAccepted, Head: "sha1"}},
		{"no review, said to need none, and a low-risk merge gate", runnerv1.Ship{WithoutReview: true, Head: "sha1", MergeGateDecision: contract.GateApprove, MergeGateRisk: contract.RiskLow, MergeGateReason: "judged the diff"}},
	}
	settings := []struct{ atHandOff, atLook, fork bool }{{true, true, false}, {false, true, false}, {true, false, false}, {true, true, true}}
	found := witnesses{
		"a merge": false,
		"a hand-off held for the merge gate the pipeline requires":    false,
		"a hand-off held for the review the pipeline requires":        false,
		"a hand-off held by a merge step in observe mode":             false,
		"a merge stopped by auto-merge turned off after the hand-off": false,
		"a forked job's pull request left for a person":               false,
	}
	for _, step := range steps {
		policy, _ := contract.ParseMergeStep(step)
		for _, r := range reports {
			for _, s := range settings {
				e := newMergingEngine(t)
				pipeline := mergingPipeline()
				pipeline.Steps[2].Run = step
				factoryOf(e).Pipelines["default"] = pipeline
				setAutoMerge(e, "owner/repo", s.atHandOff)
				var job jobstore.NewJob
				if s.fork {
					job.ForkOf, job.BaseSHA = "j_first", evalBase
				}
				pull, gate := toMergeGateRunOf(t, e, job)
				report := r.report
				end(t, e, gate, &report)
				setAutoMerge(e, "owner/repo", s.atLook)
				checkPRs(t, e)
				merged := len(pull.Merged) > 0
				gateOK := report.MergeGateDecision == contract.GateApprove && report.MergeGateRisk == contract.RiskLow || report.MergeGateDecision == "" && !policy.RequireGate
				reviewOK := report.Verdict == runnerv1.ReviewAccepted || report.Verdict == "" && policy.WithoutReview
				rules := gateOK && reviewOK && !policy.Observe
				if merged && !(rules && s.atHandOff && s.atLook && !s.fork) {
					t.Fatalf("%s: broken: the control plane merged a pull request whose merge step is %q, handed over with %s, with the project's auto-merge %t at the hand-off and %t at the look, of a forked job: %t",
						mergeRule, step, r.name, s.atHandOff, s.atLook, s.fork)
				}
				found.see("a merge", merged)
				found.see("a hand-off held for the merge gate the pipeline requires", policy.RequireGate && report.MergeGateDecision == "" && !merged)
				found.see("a hand-off held for the review the pipeline requires", !policy.WithoutReview && report.Verdict == "" && !merged)
				found.see("a hand-off held by a merge step in observe mode", policy.Observe && !merged)
				found.see("a merge stopped by auto-merge turned off after the hand-off", rules && s.atHandOff && !s.atLook && !merged)
				found.see("a forked job's pull request left for a person", rules && s.fork && !merged)
			}
		}
	}
	found.require(t, mergeRule)
}
