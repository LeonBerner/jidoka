package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// handedOver runs a ticket whose run hands its pull request, #42, to the
// control plane, as jidoka merge does. A request with no head names the pull
// request's head, sha1, as jidoka merge would.
func handedOver(t *testing.T, autoMerge bool, request *runnerv1.Ship) (*Engine, *forgetest.Pull, jobstore.Ticket) {
	t.Helper()
	if request != nil && request.Head == "" {
		named := *request
		named.Head = "sha1"
		request = &named
	}
	return handedOverOn(t, newEngine(t), autoMerge, request)
}

// handedOverOn is handedOver on an engine the test set up.
func handedOverOn(t *testing.T, e *Engine, autoMerge bool, request *runnerv1.Ship) (*Engine, *forgetest.Pull, jobstore.Ticket) {
	t.Helper()
	e.AutoMerge = autoMerge
	withPR(e)
	pull := &forgetest.Pull{
		PR:     forge.PullRequest{Number: 42, URL: "https://github.com/owner/repo/pull/42", State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"},
		Checks: []forge.Check{{Name: "test", State: forge.CheckPending}},
	}
	fakeForge(e).SetPull("owner/repo", pull)
	ticket := newTicket(t, e, "api")
	run := assignRun(t, e)
	completion := succeed(runnerv1.OutcomeNoChange, "Merges once its checks pass: https://github.com/owner/repo/pull/42")
	completion.Ship = request
	if err := e.Complete(t.Context(), run.RunID, completion); err != nil {
		t.Fatal(err)
	}
	return e, pull, ticket
}

func checkPRs(t *testing.T, e *Engine) {
	t.Helper()
	if err := e.CheckPRs(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// The run ends as soon as the pull request is handed over, so its runner slot
// is free, and the control plane merges it once its checks pass.
func TestAHandedOverPullRequestMergesOnceItsChecksPass(t *testing.T) {
	e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted})
	runList, err := e.Runs.ForJob(t.Context(), ticket.ID)
	if err != nil || len(runList) != 1 || runList[0].Status != runs.Succeeded {
		t.Fatalf("runs = %+v, err = %v", runList, err)
	}
	if got := ticketOf(t, e, ticket.ID); got.State != jobs.PRReady || got.Shipping == "" {
		t.Fatalf("ticket = %+v", got)
	}
	checkPRs(t, e)
	if got := ticketOf(t, e, ticket.ID); got.State != jobs.PRReady || len(pull.Merged) != 0 {
		t.Fatalf("merged while a check runs: %+v, %v", got, pull.Merged)
	}
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
	checkPRs(t, e)
	got := ticketOf(t, e, ticket.ID)
	if got.State != jobs.Done || got.PRState != jobs.PRMerged || got.MergedAt == nil || got.Shipping != "" || len(pull.Merged) != 1 || pull.Merged[0] != "sha1" {
		t.Fatalf("ticket = %+v, merged %v", got, pull.Merged)
	}
	if message := lastMessage(t, e, ticket.ID); message != "Merged: https://github.com/owner/repo/pull/42" {
		t.Fatalf("message = %q", message)
	}
}

// When the control plane auto-merges a PR, any human reviews submitted before
// the merge are recorded for the dashboard.
func TestAControlPlaneAutoMergeRecordsHumanReviews(t *testing.T) {
	e, pull, _ := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted})
	reviewed := time.Now().UTC().Add(-10 * time.Minute)
	fakeForge(e).SetReviews("owner/repo", 42, reviewsAt(reviewed)...)
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
	checkPRs(t, e)
	stats, err := e.Store.Stats(t.Context(), 7, "")
	if err != nil {
		t.Fatal(err)
	}
	if stats.Cycle.Merged != 1 || stats.Cycle.Reviewed != 1 || stats.Touches.Reviews != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

// A failed check fails the job, even when the pull request would have stayed
// open, and nothing merges.
func TestAFailedCheckOnAHandedOverPullRequestFailsTheJob(t *testing.T) {
	for name, request := range map[string]runnerv1.Ship{
		"accepted":        {Verdict: ship.Accepted},
		"revision needed": {Verdict: ship.RevisionNeeded, Hold: "the review still asks for changes"},
	} {
		t.Run(name, func(t *testing.T) {
			e, pull, ticket := handedOver(t, true, &request)
			pull.Checks = []forge.Check{{Name: "test", State: forge.CheckFail, Link: "https://ci.example.test/2"}}
			checkPRs(t, e)
			got := ticketOf(t, e, ticket.ID)
			if got.State != jobs.Failed || got.Shipping != "" || len(pull.Merged) != 0 {
				t.Fatalf("ticket = %+v, merged %v", got, pull.Merged)
			}
			if message := lastMessage(t, e, ticket.ID); message != `Left open: check "test" failed: https://ci.example.test/2. https://github.com/owner/repo/pull/42` {
				t.Fatalf("message = %q", message)
			}
		})
	}
}

// github.auto_merge on the control plane decides, whatever the step said.
func TestAHandedOverPullRequestStaysOpenWhenAutoMergeIsOff(t *testing.T) {
	e, pull, ticket := handedOver(t, false, &runnerv1.Ship{Verdict: ship.Accepted})
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
	checkPRs(t, e)
	got := ticketOf(t, e, ticket.ID)
	if got.State != jobs.PRReady || got.Shipping != "" || len(pull.Merged) != 0 {
		t.Fatalf("ticket = %+v, merged %v", got, pull.Merged)
	}
	// The wait is over, so the pull request is no longer looked at.
	looks := pull.Looks
	checkPRs(t, e)
	if pull.Looks != looks {
		t.Fatalf("looked again: %d, then %d", looks, pull.Looks)
	}
}

// Turning github.auto_merge off and restarting stops an in-flight pull request
// from merging once its checks pass.
func TestTurningAutoMergeOffStopsAnInFlightPullRequestFromMerging(t *testing.T) {
	e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted})
	e.AutoMerge = false
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
	checkPRs(t, e)
	got := ticketOf(t, e, ticket.ID)
	if got.State != jobs.PRReady || got.Shipping != "" || len(pull.Merged) != 0 {
		t.Fatalf("ticket = %+v, merged %v", got, pull.Merged)
	}
	if message := lastMessage(t, e, ticket.ID); message != "Left open: auto-merge is off. https://github.com/owner/repo/pull/42" {
		t.Fatalf("message = %q", message)
	}
}

// enginePresetSteps is an engine whose default pipeline runs these steps.
func enginePresetSteps(t *testing.T, steps ...runnerv1.Step) *Engine {
	t.Helper()
	e := newEngine(t)
	e.Factory = &factory.Factory{Presets: map[string]factory.Preset{"default": {Name: "default", Steps: steps}}}
	return e
}

// A container runner reports its own result, so a pipeline with no jidoka
// merge step never hands its pull request to the control plane, whatever its
// run reports.
func TestAPipelineWithoutAMergeStepNeverHandsOverItsPullRequest(t *testing.T) {
	e := enginePresetSteps(t, runnerv1.Step{Name: "implement", Run: "claude -p"}, runnerv1.Step{Name: "publish", Run: "publish.sh"})
	e, pull, ticket := handedOverOn(t, e, true, &runnerv1.Ship{WithoutReview: true, Head: "sha1", MergeGateDecision: ship.GateApprove, MergeGateRisk: ship.RiskLow})
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
	checkPRs(t, e)
	got := ticketOf(t, e, ticket.ID)
	if got.State != jobs.PRReady || got.Shipping != "" || got.MergeGateDecision != "" || len(pull.Merged) != 0 {
		t.Fatalf("ticket = %+v, merged %v", got, pull.Merged)
	}
}

// The merge rules come from the pipeline's merge step, not from what the run
// wrote: a run cannot drop the review or the merge gate the pipeline asks for.
func TestThePipelinesMergeStepSetsTheMergeRules(t *testing.T) {
	for name, tc := range map[string]struct {
		run     string
		request runnerv1.Ship
		hold    string
	}{
		"review required":    {"jidoka merge --require-gate", runnerv1.Ship{WithoutReview: true, Head: "sha1", MergeGateDecision: ship.GateApprove, MergeGateRisk: ship.RiskLow}, ship.ErrNoReview.Error()},
		"gate required":      {"jidoka merge --without-review --require-gate", runnerv1.Ship{WithoutReview: true, Head: "sha1"}, ship.ErrNoGate.Error()},
		"observe mode":       {"JIDOKA_AUTO_MERGE=false jidoka merge --without-review", runnerv1.Ship{WithoutReview: true, Head: "sha1"}, "auto-merge is off"},
		"no head":            {"jidoka merge --without-review", runnerv1.Ship{WithoutReview: true}, ship.ErrNoHead.Error()},
		"merges when it may": {"jidoka merge --without-review", runnerv1.Ship{Head: "sha1"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := enginePresetSteps(t, runnerv1.Step{Name: "work", Run: "claude -p"}, runnerv1.Step{Name: "merge", Run: tc.run})
			e, pull, ticket := handedOverOn(t, e, true, &tc.request)
			var watch ship.Watch
			if err := json.Unmarshal([]byte(ticketOf(t, e, ticket.ID).Shipping), &watch); err != nil {
				t.Fatal(err)
			}
			if watch.Hold != tc.hold {
				t.Fatalf("hold = %q, want %q", watch.Hold, tc.hold)
			}
			pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
			checkPRs(t, e)
			if merged := len(pull.Merged) == 1; merged != (tc.hold == "") {
				t.Fatalf("merged %v with hold %q", pull.Merged, tc.hold)
			}
		})
	}
}

func TestAPullRequestNotHandedOverIsOnlyWatched(t *testing.T) {
	e, pull, ticket := handedOver(t, true, nil)
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
	checkPRs(t, e)
	if got := ticketOf(t, e, ticket.ID); got.State != jobs.PRReady || got.Shipping != "" || pull.Looks != 0 {
		t.Fatalf("ticket = %+v, looks %d", got, pull.Looks)
	}
}

// A job asked to run again while its checks run stops waiting for them.
func TestRunningAJobAgainEndsTheWaitForItsChecks(t *testing.T) {
	e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted})
	if _, err := e.Store.Rerun(t.Context(), ticket.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
	checkPRs(t, e)
	if got := ticketOf(t, e, ticket.ID); got.State != jobs.Working || got.Shipping != "" || len(pull.Merged) != 0 {
		t.Fatalf("ticket = %+v, merged %v", got, pull.Merged)
	}
}

// A job cancelled or run again while GitHub is asked about its pull request
// is not looked at, so nothing merges on GitHub that the job no longer wants.
func TestAJobStoppedWhileItsPullRequestIsFoundIsNotMerged(t *testing.T) {
	for name, stop := range map[string]func(*Engine, string) error{
		"cancelled": func(e *Engine, id string) error {
			_, err := e.Store.Cancel(context.Background(), id, "alice")
			return err
		},
		"run again": func(e *Engine, id string) error {
			_, err := e.Store.Rerun(context.Background(), id, "alice")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted})
			pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
			fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) {
				if err := stop(e, ticket.ID); err != nil {
					t.Fatal(err)
				}
				return &forge.PR{Number: 42}, nil
			}
			checkPRs(t, e)
			if pull.Looks != 0 || len(pull.Merged) != 0 {
				t.Fatalf("looked %d times, merged %v", pull.Looks, pull.Merged)
			}
		})
	}
}

// When GitHub reports a new pull request on the branch, the look that follows
// is still recorded, so the wait goes on from where it got to.
func TestALookAfterANewPullRequestResultIsKept(t *testing.T) {
	e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
	fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) { return &forge.PR{Number: 43}, nil }
	pull.PR.Number, pull.PR.MergeState = 43, forge.MergeBehind
	fakeForge(e).SetPull("owner/repo", pull)
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
	checkPRs(t, e)
	got := ticketOf(t, e, ticket.ID)
	if got.PRNumber != 43 || !strings.Contains(got.Shipping, `"old_head":"sha1"`) || !strings.Contains(got.Shipping, `"updates":1`) {
		t.Fatalf("ticket = %+v", got)
	}
}

// A job cancelled or run again while LookOnce is fetching its checks must not
// merge or update the branch on GitHub.
func TestAJobStoppedWhileChecksAreFetchedIsNotMergedOrUpdated(t *testing.T) {
	cases := []struct {
		name      string
		mergeStat forge.MergeState
		stop      func(*Engine, string) error
		wantState jobs.State
	}{
		{
			name:      "cancelled before merge",
			mergeStat: forge.MergeReady,
			stop: func(e *Engine, id string) error {
				_, err := e.Store.Cancel(context.Background(), id, "alice")
				return err
			},
			wantState: jobs.Cancelled,
		},
		{
			name:      "rerun before merge",
			mergeStat: forge.MergeReady,
			stop: func(e *Engine, id string) error {
				_, err := e.Store.Rerun(context.Background(), id, "alice")
				return err
			},
			wantState: jobs.Working,
		},
		{
			name:      "cancelled before update branch",
			mergeStat: forge.MergeBehind,
			stop: func(e *Engine, id string) error {
				_, err := e.Store.Cancel(context.Background(), id, "alice")
				return err
			},
			wantState: jobs.Cancelled,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
			pull.PR.MergeState = tc.mergeStat
			pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
			pull.OnChecks = func() {
				if err := tc.stop(e, ticket.ID); err != nil {
					t.Fatal(err)
				}
			}
			checkPRs(t, e)
			got := ticketOf(t, e, ticket.ID)
			if got.State != tc.wantState || len(pull.Merged) != 0 || pull.Updated != 0 {
				t.Fatalf("ticket = %+v, merged=%v, updated=%d", got, pull.Merged, pull.Updated)
			}
		})
	}
}

// A transient merge error (like a gh timeout) keeps the ticket shipping so the
// next poll merges it once GitHub responds.
func TestATransientMergeFailureKeepsShippingAndRetries(t *testing.T) {
	e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
	pull.MergeErr = forge.Classify(forge.Transient, errors.New("gh merge pull request failed (timeout): signal: killed"))

	if err := e.CheckPRs(t.Context()); err == nil {
		t.Fatal("CheckPRs returned nil, want transient merge error")
	}
	got := ticketOf(t, e, ticket.ID)
	if got.State != jobs.PRReady || got.Shipping == "" || len(pull.Merged) != 1 {
		t.Fatalf("after transient error: ticket = %+v, merged = %v", got, pull.Merged)
	}

	pull.MergeErr = nil
	checkPRs(t, e)
	got = ticketOf(t, e, ticket.ID)
	if got.State != jobs.Done || got.PRState != jobs.PRMerged || got.Shipping != "" || len(pull.Merged) != 2 {
		t.Fatalf("after retry: ticket = %+v, merged = %v", got, pull.Merged)
	}
}

// If a transient merge error happens on the first look after a branch update,
// the adopted head commit is persisted so a subsequent unreviewed push is
// rejected instead of mistaken for Jidoka's own branch update.
func TestATransientMergeFailureAfterBranchUpdateLocksTheNewHead(t *testing.T) {
	e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
	pull.PR.MergeState = forge.MergeBehind
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
	checkPRs(t, e)
	if got := ticketOf(t, e, ticket.ID); !strings.Contains(got.Shipping, `"old_head":"sha1"`) {
		t.Fatalf("expected old_head after branch update: %+v", got)
	}

	// Branch update lands as sha2 with passing checks, but Merge times out.
	pull.PR.HeadSHA = "sha2"
	pull.PR.MergeState = forge.MergeReady
	pull.MergeErr = forge.Classify(forge.Transient, errors.New("gh merge pull request failed (timeout): signal: killed"))
	if err := e.CheckPRs(t.Context()); err == nil {
		t.Fatal("CheckPRs returned nil, want transient merge error")
	}
	got := ticketOf(t, e, ticket.ID)
	if strings.Contains(got.Shipping, `"old_head"`) || !strings.Contains(got.Shipping, `"head":"sha2"`) {
		t.Fatalf("normalized head was not persisted: %+v", got)
	}

	// An unreviewed commit sha3 is pushed before the retry.
	pull.PR.HeadSHA = "sha3"
	pull.MergeErr = nil
	checkPRs(t, e)
	got = ticketOf(t, e, ticket.ID)
	if got.State != jobs.PRReady || got.Shipping != "" || len(pull.Merged) != 1 {
		t.Fatalf("unreviewed commit sha3 should have been left open: ticket = %+v, merged = %v", got, pull.Merged)
	}
	if message := lastMessage(t, e, ticket.ID); !strings.Contains(message, "commits pushed after the review") {
		t.Fatalf("message = %q", message)
	}
}

func TestMergeGateVerdictPersistsOnTicketFromShipRequest(t *testing.T) {
	for _, tc := range []struct {
		name     string
		request  *runnerv1.Ship
		decision string
		risk     string
		reason   string
		merges   bool
	}{
		{
			name: "low risk approve",
			request: &runnerv1.Ship{
				Verdict:           ship.Accepted,
				Head:              "sha1",
				MergeGateDecision: ship.GateApprove,
				MergeGateRisk:     ship.RiskLow,
				MergeGateReason:   "Docs-only change.",
			},
			decision: ship.GateApprove,
			risk:     ship.RiskLow,
			reason:   "Docs-only change.",
			merges:   true,
		},
		{
			name: "medium risk held",
			request: &runnerv1.Ship{
				Verdict:           ship.Accepted,
				Hold:              "merge gate requires human review (medium risk): Touches API schema.",
				Head:              "sha1",
				MergeGateDecision: ship.GateApprove,
				MergeGateRisk:     ship.RiskMedium,
				MergeGateReason:   "Touches API schema.",
			},
			decision: ship.GateApprove,
			risk:     ship.RiskMedium,
			reason:   "Touches API schema.",
		},
		{
			name: "high risk held",
			request: &runnerv1.Ship{
				Verdict:           ship.Accepted,
				Hold:              "merge gate requires human review (high risk): Destructive migration.",
				Head:              "sha1",
				MergeGateDecision: ship.GateHumanReview,
				MergeGateRisk:     ship.RiskHigh,
				MergeGateReason:   "Destructive migration.",
			},
			decision: ship.GateHumanReview,
			risk:     ship.RiskHigh,
			reason:   "Destructive migration.",
		},
		{
			name:    "no merge gate",
			request: &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"},
			merges:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, pull, ticket := handedOver(t, true, tc.request)
			got := ticketOf(t, e, ticket.ID)
			if got.MergeGateDecision != tc.decision || got.MergeGateRisk != tc.risk || got.MergeGateReason != tc.reason {
				t.Fatalf("after handoff: ticket = %+v, want %s/%s/%q", got, tc.decision, tc.risk, tc.reason)
			}

			pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
			checkPRs(t, e)
			after := ticketOf(t, e, ticket.ID)
			if tc.merges && after.State != jobs.Done {
				t.Fatalf("expected merged done state, got %+v", after)
			}
			if !tc.merges && after.State != jobs.PRReady {
				t.Fatalf("expected held pr_ready state, got %+v", after)
			}
			if after.MergeGateDecision != tc.decision || after.MergeGateRisk != tc.risk || after.MergeGateReason != tc.reason {
				t.Fatalf("after checks: ticket = %+v, want %s/%s/%q", after, tc.decision, tc.risk, tc.reason)
			}
		})
	}
}

type recordingNotifier struct {
	notified []jobstore.Ticket
}

func (r *recordingNotifier) Notify(ticket jobstore.Ticket) {
	r.notified = append(r.notified, ticket)
}

func TestPRStewardRequeuesFailedCheckAndMergesWithoutCountingHumanReruns(t *testing.T) {
	e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
	log := &bytes.Buffer{}
	notifier := &recordingNotifier{}
	e.Log = log
	e.Notify = notifier
	e.StewardRetries = 2

	pull.Checks = []forge.Check{{Name: "Linux checks", State: forge.CheckFail, Link: "https://ci.example.test/99"}}
	checkPRs(t, e)

	got := ticketOf(t, e, ticket.ID)
	if got.State != jobs.Working || got.Shipping != "" || got.StewardRetries != 1 || got.PRNumber != 42 {
		t.Fatalf("after steward requeue: ticket = %+v", got)
	}
	if len(notifier.notified) != 0 {
		t.Fatalf("steward requeue should not notify a person: %+v", notifier.notified)
	}
	if !strings.Contains(log.String(), "jidoka: job "+ticket.ID+": pull request #42: steward attempt 1/2:") {
		t.Fatalf("log = %q", log.String())
	}

	// Next agent run runs on the same branch and sees actionable steward instructions.
	run := assignRun(t, e)
	if run.Branch != ticket.Branch() {
		t.Fatalf("branch = %q, want %q", run.Branch, ticket.Branch())
	}
	if !strings.Contains(run.Prompt, `PR Steward (attempt 1/2): check "Linux checks" failed (https://ci.example.test/99).`) ||
		!strings.Contains(run.Prompt, "origin/HEAD") ||
		!strings.Contains(run.Prompt, "review and merge-gate") {
		t.Fatalf("prompt = %q", run.Prompt)
	}

	// Steward run fixes the failure and hands off new head sha2.
	pull.PR.HeadSHA = "sha2"
	pull.Checks = []forge.Check{{Name: "Linux checks", State: forge.CheckPass}}
	completion := succeed(runnerv1.OutcomeNoChange, "Fixed failing check")
	completion.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha2"}
	if err := e.Complete(t.Context(), run.RunID, completion); err != nil {
		t.Fatal(err)
	}
	checkPRs(t, e)

	final := ticketOf(t, e, ticket.ID)
	if final.State != jobs.Done || final.PRState != jobs.PRMerged || len(pull.Merged) != 1 || pull.Merged[0] != "sha2" {
		t.Fatalf("final = %+v, merged = %v", final, pull.Merged)
	}
	stats, err := e.Store.Stats(t.Context(), 7, "")
	if err != nil {
		t.Fatal(err)
	}
	if stats.Touches.Reruns != 0 || stats.Touches.Replies != 0 {
		t.Fatalf("steward retries inflated human touches: %+v", stats.Touches)
	}
}

func TestPRStewardRequeuesMergeConflicts(t *testing.T) {
	for _, tc := range []struct {
		name       string
		mergeState forge.MergeState
		checks     []forge.Check
		updateErr  error
	}{
		{
			name:       "DIRTY merge state",
			mergeState: forge.MergeConflicting,
			checks:     []forge.Check{{Name: "test", State: forge.CheckPending}},
		},
		{
			name:       "UpdateBranch conflict error",
			mergeState: forge.MergeBehind,
			checks:     []forge.Check{{Name: "test", State: forge.CheckPass}},
			updateErr:  forge.Classify(forge.Conflict, errors.New("merge conflict between base and head")),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
			log := &bytes.Buffer{}
			e.Log = log
			e.StewardRetries = 2
			pull.PR.MergeState = tc.mergeState
			pull.Checks = tc.checks
			pull.UpdateErr = tc.updateErr

			checkPRs(t, e)

			got := ticketOf(t, e, ticket.ID)
			if got.State != jobs.Working || got.Shipping != "" || got.StewardRetries != 1 {
				t.Fatalf("ticket = %+v", got)
			}
			if !strings.Contains(log.String(), "steward attempt 1/2: merge conflict") {
				t.Fatalf("log = %q", log.String())
			}
			run := assignRun(t, e)
			if run.Branch != ticket.Branch() || !strings.Contains(run.Prompt, "PR Steward (attempt 1/2): merge conflict") || !strings.Contains(run.Prompt, "origin/HEAD") {
				t.Fatalf("run = %+v", run)
			}

			// Resolve conflict and merge cleanly.
			pull.PR.HeadSHA = "sha2"
			pull.PR.MergeState = forge.MergeReady
			pull.UpdateErr = nil
			pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
			completion := succeed(runnerv1.OutcomeNoChange, "Resolved conflict")
			completion.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha2"}
			if err := e.Complete(t.Context(), run.RunID, completion); err != nil {
				t.Fatal(err)
			}
			checkPRs(t, e)

			final := ticketOf(t, e, ticket.ID)
			if final.State != jobs.Done || final.PRState != jobs.PRMerged || len(pull.Merged) != 1 || pull.Merged[0] != "sha2" {
				t.Fatalf("final = %+v, merged = %v", final, pull.Merged)
			}
		})
	}
}

func TestPRStewardExhaustionFallsBackToFailedOrLeftOpen(t *testing.T) {
	t.Run("CI failure exhausts retries and fails", func(t *testing.T) {
		e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
		notifier := &recordingNotifier{}
		e.Notify = notifier
		e.StewardRetries = 2
		pull.Checks = []forge.Check{{Name: "test", State: forge.CheckFail, Link: "https://ci.example.test/fail"}}

		for attempt := 1; attempt <= 2; attempt++ {
			checkPRs(t, e)
			got := ticketOf(t, e, ticket.ID)
			if got.State != jobs.Working || got.StewardRetries != attempt {
				t.Fatalf("attempt %d: ticket = %+v", attempt, got)
			}
			run := assignRun(t, e)
			head := "sha" + string(rune('1'+attempt))
			pull.PR.HeadSHA = head
			completion := succeed(runnerv1.OutcomeNoChange, "Tried fix")
			completion.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: head}
			if err := e.Complete(t.Context(), run.RunID, completion); err != nil {
				t.Fatal(err)
			}
		}

		// Third failure exhausts the 2/2 cap and marks the ticket failed.
		checkPRs(t, e)
		got := ticketOf(t, e, ticket.ID)
		if got.State != jobs.Failed || got.Shipping != "" || got.StewardRetries != 2 {
			t.Fatalf("after exhaustion: ticket = %+v", got)
		}
		if msg := lastMessage(t, e, ticket.ID); !strings.Contains(msg, `check "test" failed`) || !strings.Contains(msg, "PR Steward exhausted 2/2 retries") {
			t.Fatalf("message = %q", msg)
		}
		if len(notifier.notified) != 1 || notifier.notified[0].State != jobs.Failed {
			t.Fatalf("notified = %+v", notifier.notified)
		}
	})

	t.Run("merge conflict exhausts retries and leaves PR open", func(t *testing.T) {
		e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
		notifier := &recordingNotifier{}
		e.Notify = notifier
		e.StewardRetries = 1
		pull.PR.MergeState = forge.MergeConflicting

		checkPRs(t, e)
		run := assignRun(t, e)
		pull.PR.HeadSHA = "sha2"
		completion := succeed(runnerv1.OutcomeNoChange, "Tried rebase")
		completion.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha2"}
		if err := e.Complete(t.Context(), run.RunID, completion); err != nil {
			t.Fatal(err)
		}

		// Second conflict exhausts 1/1 and leaves PR open for a person.
		checkPRs(t, e)
		got := ticketOf(t, e, ticket.ID)
		if got.State != jobs.PRReady || got.Shipping != "" || got.StewardRetries != 1 {
			t.Fatalf("after exhaustion: ticket = %+v", got)
		}
		if msg := lastMessage(t, e, ticket.ID); !strings.Contains(msg, "merge conflicts") || !strings.Contains(msg, "PR Steward exhausted 1/1 retries") {
			t.Fatalf("message = %q", msg)
		}
		if len(notifier.notified) != 1 || notifier.notified[0].State != jobs.PRReady {
			t.Fatalf("notified = %+v", notifier.notified)
		}
	})
}

func TestPRStewardDisabledWhenZero(t *testing.T) {
	t.Run("CI failure fails immediately", func(t *testing.T) {
		e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
		e.StewardRetries = 0
		pull.Checks = []forge.Check{{Name: "test", State: forge.CheckFail, Link: "https://ci.example.test/2"}}
		checkPRs(t, e)
		got := ticketOf(t, e, ticket.ID)
		if got.State != jobs.Failed || got.StewardRetries != 0 {
			t.Fatalf("ticket = %+v", got)
		}
		if msg := lastMessage(t, e, ticket.ID); strings.Contains(msg, "PR Steward") {
			t.Fatalf("unexpected steward text when disabled: %q", msg)
		}
	})

	t.Run("merge conflict leaves open immediately", func(t *testing.T) {
		e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
		e.StewardRetries = 0
		pull.PR.MergeState = forge.MergeConflicting
		checkPRs(t, e)
		got := ticketOf(t, e, ticket.ID)
		if got.State != jobs.PRReady || got.Shipping != "" || got.StewardRetries != 0 {
			t.Fatalf("ticket = %+v", got)
		}
		if msg := lastMessage(t, e, ticket.ID); strings.Contains(msg, "PR Steward") {
			t.Fatalf("unexpected steward text when disabled: %q", msg)
		}
	})
}

func TestPRStewardNeverTriggersOnHumanCommits(t *testing.T) {
	e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
	e.StewardRetries = 2
	// A person pushed commit sha9 on top of the reviewed head, and the branch is DIRTY with failing checks.
	pull.PR.HeadSHA = "sha9"
	pull.PR.MergeState = forge.MergeConflicting
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckFail}}

	checkPRs(t, e)
	got := ticketOf(t, e, ticket.ID)
	if got.State != jobs.PRReady || got.Shipping != "" || got.StewardRetries != 0 {
		t.Fatalf("human commits triggered steward: ticket = %+v", got)
	}
	if msg := lastMessage(t, e, ticket.ID); !strings.Contains(msg, "commits pushed after the review") {
		t.Fatalf("message = %q", msg)
	}
}

func TestPRStewardPreservesRetryCapAcrossControlPlaneRestart(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "tickets.db")
	pull := &forgetest.Pull{
		PR:     forge.PullRequest{Number: 42, URL: "https://github.com/owner/repo/pull/42", State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"},
		Checks: []forge.Check{{Name: "test", State: forge.CheckFail, Link: "https://ci.example.test/1"}},
	}
	github := forgetest.New()
	github.SetPull("owner/repo", pull)
	makeEngine := func(store *jobstore.Store, runs *runstore.Store) *Engine {
		e := New(Options{
			Store:          store,
			Runs:           runs,
			Factory:        &factory.Factory{Presets: map[string]factory.Preset{"default": testPreset()}},
			RunTimeout:     time.Hour,
			Handle:         "jidoka-bot",
			AutoMerge:      true,
			StewardRetries: 2,
			Forges:         github.Forges(),
		})
		return e
	}

	store1DB, err := database.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	runs1 := runstore.New(store1DB)
	store1 := jobstore.New(store1DB, runs1)
	e1 := makeEngine(store1, runs1)
	ticket := newTicket(t, e1, "api")
	github.SetPR("owner/repo", ticket.Branch(), &forge.PR{Number: 42})
	run1 := assignRun(t, e1)
	c1 := succeed(runnerv1.OutcomeNoChange, "Opened PR")
	c1.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"}
	if err := e1.Complete(t.Context(), run1.RunID, c1); err != nil {
		t.Fatal(err)
	}

	// Steward attempt 1/2 before restart.
	checkPRs(t, e1)
	run2 := assignRun(t, e1)
	pull.PR.HeadSHA = "sha2"
	c2 := succeed(runnerv1.OutcomeNoChange, "Steward fix 1")
	c2.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha2"}
	if err := e1.Complete(t.Context(), run2.RunID, c2); err != nil {
		t.Fatal(err)
	}
	if err := store1DB.Close(); err != nil {
		t.Fatal(err)
	}

	// Control plane restarts with a fresh Store and Engine on the same SQLite DB.
	store2DB, err := database.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	runs2 := runstore.New(store2DB)
	store2 := jobstore.New(store2DB, runs2)
	defer store2DB.Close()
	e2 := makeEngine(store2, runs2)

	// Steward attempt 2/2 after restart.
	checkPRs(t, e2)
	got := ticketOf(t, e2, ticket.ID)
	if got.State != jobs.Working || got.StewardRetries != 2 {
		t.Fatalf("after restart attempt 2: ticket = %+v", got)
	}
	run3 := assignRun(t, e2)
	pull.PR.HeadSHA = "sha3"
	c3 := succeed(runnerv1.OutcomeNoChange, "Steward fix 2")
	c3.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha3"}
	if err := e2.Complete(t.Context(), run3.RunID, c3); err != nil {
		t.Fatal(err)
	}

	// Next failure hits the persisted 2/2 cap and fails instead of looping.
	checkPRs(t, e2)
	got = ticketOf(t, e2, ticket.ID)
	if got.State != jobs.Failed || got.StewardRetries != 2 {
		t.Fatalf("after restart cap: ticket = %+v", got)
	}
	if msg := lastMessage(t, e2, ticket.ID); !strings.Contains(msg, "PR Steward exhausted 2/2 retries") {
		t.Fatalf("message = %q", msg)
	}
}

// A stale LookOnce result must not overwrite a newer PR generation's watch or
// mark the newer generation failed when StewardRequeue declines due to a
// concurrent rerun completing during LookOnce.
func TestPRStewardIgnoresStaleGenerationDuringLookOnce(t *testing.T) {
	e, pull, ticket := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"})
	e.StewardRetries = 2
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckFail, Link: "https://ci.example.test/fail"}}

	newer := time.Now().UTC().Add(time.Hour)
	raced := false
	pull.OnChecks = func() {
		if raced {
			return
		}
		raced = true
		e.Store.SetClock(func() time.Time { return newer })
		if _, err := e.Store.Rerun(t.Context(), ticket.ID, "alice"); err != nil {
			t.Fatal(err)
		}
		run := assignRun(t, e)
		completion := succeed(runnerv1.OutcomeNoChange, "New generation ready on sha2")
		completion.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha2"}
		if err := e.Complete(t.Context(), run.RunID, completion); err != nil {
			t.Fatal(err)
		}
	}

	checkPRs(t, e)

	got := ticketOf(t, e, ticket.ID)
	if got.State != jobs.PRReady || got.StewardRetries != 0 || !strings.Contains(got.Shipping, `"head":"sha2"`) {
		t.Fatalf("stale look clobbered newer generation: ticket = %+v", got)
	}
	if got.PRStateAt == nil || !got.PRStateAt.Equal(newer) {
		t.Fatalf("PRStateAt = %v, want %v", got.PRStateAt, newer)
	}
	if msg := lastMessage(t, e, ticket.ID); msg != "New generation ready on sha2" {
		t.Fatalf("message = %q, want newer generation message", msg)
	}
}

func TestPRStewardDefersWhenSameScheduleTicketIsWorking(t *testing.T) {
	e := newEngine(t)
	e.AutoMerge = true
	e.StewardRetries = 2
	withPR(e)
	pull := &forgetest.Pull{
		PR:     forge.PullRequest{Number: 42, URL: "https://github.com/owner/repo/pull/42", State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"},
		Checks: []forge.Check{{Name: "test", State: forge.CheckFail, Link: "https://ci.example.test/fail"}},
	}
	fakeForge(e).SetPull("owner/repo", pull)

	first, created, err := e.Store.CreateTicket(t.Context(), jobstore.NewTicket{
		Source:    "schedule:nightly",
		Repo:      "owner/repo",
		Title:     "Nightly 1",
		Body:      "Do nightly work",
		Agent:     "default",
		CreatedBy: "schedule",
		SourceKey: "sched:nightly:1",
	})
	if err != nil || !created {
		t.Fatalf("create first schedule ticket: created=%v err=%v", created, err)
	}
	run := assignRun(t, e)
	completion := succeed(runnerv1.OutcomeNoChange, "Merges once its checks pass: https://github.com/owner/repo/pull/42")
	completion.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"}
	if err := e.Complete(t.Context(), run.RunID, completion); err != nil {
		t.Fatal(err)
	}

	// Start a newer working ticket on the same schedule.
	second, created, err := e.Store.CreateTicket(t.Context(), jobstore.NewTicket{
		Source:    "schedule:nightly",
		Repo:      "owner/repo",
		Title:     "Nightly 2",
		Body:      "Do nightly work again",
		Agent:     "default",
		CreatedBy: "schedule",
		SourceKey: "sched:nightly:2",
	})
	if err != nil || !created {
		t.Fatalf("create second schedule ticket: created=%v err=%v", created, err)
	}

	// PR watch tick defers cleanly without error or failing the ticket.
	checkPRs(t, e)
	got := ticketOf(t, e, first.ID)
	if got.State != jobs.PRReady || got.StewardRetries != 0 || got.Shipping == "" {
		t.Fatalf("first ticket while schedule active = %+v, want pr_ready with watch intact", got)
	}

	// Once the newer scheduled ticket finishes, PR Steward requeues the first ticket.
	secondRun := assignRun(t, e)
	if secondRun.TicketID != second.ID {
		t.Fatalf("claimed ticket %s, want the newer schedule ticket %s", secondRun.TicketID, second.ID)
	}
	finished := runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Nothing to do"}
	if _, _, err := e.Store.CompleteRun(t.Context(), runstore.Completion{RunID: secondRun.RunID, Status: runs.Succeeded, Report: &finished}, jobs.RunEnded{Report: &finished}, nil, nil); err != nil {
		t.Fatal(err)
	}
	checkPRs(t, e)
	got = ticketOf(t, e, first.ID)
	if got.State != jobs.Working || got.StewardRetries != 1 || got.Shipping != "" {
		t.Fatalf("first ticket after schedule cleared = %+v, want working with StewardRetries=1", got)
	}
}
