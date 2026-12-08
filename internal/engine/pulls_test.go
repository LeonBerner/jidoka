package engine

import (
	"context"
	"errors"
	"fmt"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/insights"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// githubPRs answers FindPR from a map of PR states, and counts the calls.
type githubPRs struct {
	pr    forge.PR
	calls int
	err   error
}

func (g *githubPRs) find(_ context.Context, _ forge.RepoRef, _ string) (*forge.PR, error) {
	g.calls++
	if g.err != nil {
		return nil, g.err
	}
	pr := g.pr
	return &pr, nil
}

func jobWithOpenPR(t *testing.T) (*Engine, *githubPRs, jobstore.Job) {
	t.Helper()
	e := newEngine(t)
	github := &githubPRs{pr: forge.PR{Number: 42}}
	fakeForge(e).FindPRFunc = github.find
	job := newJob(t, e, "api")
	prReady(t, e, job)
	github.calls = 0
	return e, github, job
}

func jobOf(t *testing.T, e *Engine, id string) jobstore.Job {
	t.Helper()
	job, err := e.Store.Job(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func TestAMergedPRIsRecordedAndThenNoLongerChecked(t *testing.T) {
	e, github, job := jobWithOpenPR(t)
	if got := jobOf(t, e, job.ID); got.PRState != jobs.PROpen || got.PRStateAt == nil {
		t.Fatalf("a job that opened a PR: %+v", got)
	}
	checkPRs(t, e)
	if got := jobOf(t, e, job.ID); got.State != jobs.PRReady || got.PRState != jobs.PROpen {
		t.Fatalf("still open: %+v", got)
	}
	merged := time.Date(2026, 11, 20, 10, 30, 0, 0, time.UTC)
	github.pr = forge.PR{Number: 42, Merged: true, ChangedAt: merged}
	checkPRs(t, e)
	got := jobOf(t, e, job.ID)
	if got.State != jobs.Done || got.PRState != jobs.PRMerged || !got.PRStateAt.Equal(merged) || got.MergedAt == nil || !got.MergedAt.Equal(merged) {
		t.Fatalf("merged: %+v", got)
	}
	calls := github.calls
	advance(t, e, job.ID)
	if github.calls != calls {
		t.Fatalf("a merged PR was checked again: %d calls, then %d", calls, github.calls)
	}
}

func TestAClosedPRIsRecordedWithoutAMerge(t *testing.T) {
	e, github, job := jobWithOpenPR(t)
	github.pr = forge.PR{Number: 42, Closed: true}
	checkPRs(t, e)
	got := jobOf(t, e, job.ID)
	if got.State != jobs.Done || got.PRState != jobs.PRClosed || got.PRStateAt == nil || got.MergedAt != nil {
		t.Fatalf("closed: %+v", got)
	}
}

func TestARerunJobIsNotMovedByAnOldPRCheck(t *testing.T) {
	e, github, job := jobWithOpenPR(t)
	if _, err := e.Store.Rerun(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	github.pr = forge.PR{Number: 42, Merged: true}
	advance(t, e, job.ID)
	if github.calls != 0 || state(t, e, job.ID) != jobs.Working {
		t.Fatalf("calls = %d, state = %s", github.calls, state(t, e, job.ID))
	}
}

func TestAMergedPRRecordsWhenItOpenedAndWhoReviewedIt(t *testing.T) {
	e, github, job := jobWithOpenPR(t)
	now := time.Now().UTC()
	opened, reviewed, merged := now.Add(-3*time.Hour), now.Add(-2*time.Hour), now.Add(-time.Hour)
	var asked []string
	fakeForge(e).ReviewsFunc = func(_ context.Context, repository forge.RepoRef, number int) ([]forge.Review, error) {
		asked = append(asked, fmt.Sprintf("%s#%d", repository, number))
		return reviewsAt(reviewed, reviewed), nil
	}
	github.pr = forge.PR{Number: 42, OpenedAt: opened}
	checkPRs(t, e)
	if len(asked) != 0 {
		t.Fatalf("an open PR's reviews were read: %v", asked)
	}
	github.pr = forge.PR{Number: 42, Merged: true, ChangedAt: merged, OpenedAt: opened}
	checkPRs(t, e)
	if len(asked) != 1 || asked[0] != "owner/repo#42" {
		t.Fatalf("reviews read for %v", asked)
	}
	stats, err := insights.New(e.Store, e.Runs).Stats(t.Context(), 7, "")
	if err != nil {
		t.Fatal(err)
	}
	if stats.Cycle.Merged != 1 || stats.Cycle.Reviewed != 1 || *stats.Cycle.ToReview.Median != time.Hour.Milliseconds() || *stats.Cycle.ReviewToMerge.Median != time.Hour.Milliseconds() || stats.Touches.Reviews != 2 {
		t.Fatalf("stats for %s: cycle = %+v, touches = %+v", job.ID, stats.Cycle, stats.Touches)
	}
}

func TestAMergedPRCountsPeoplesReviewsBeforeTheMerge(t *testing.T) {
	e, github, _ := jobWithOpenPR(t)
	opened := time.Now().UTC().Add(-4 * time.Hour)
	merged := opened.Add(150 * time.Minute)
	fakeForge(e).SetReviews("owner/repo", 42,
		forge.Review{Login: "reviewer[bot]", Bot: true, SubmittedAt: opened.Add(30 * time.Minute)},
		forge.Review{Login: "bob", SubmittedAt: opened.Add(time.Hour)},
		forge.Review{Login: "bob", SubmittedAt: opened.Add(2 * time.Hour)},
		forge.Review{Login: "alice", SubmittedAt: opened.Add(3 * time.Hour)},
	)
	github.pr = forge.PR{Number: 42, Merged: true, ChangedAt: merged, OpenedAt: opened}
	checkPRs(t, e)
	stats, err := insights.New(e.Store, e.Runs).Stats(t.Context(), 7, "")
	if err != nil {
		t.Fatal(err)
	}
	// The bot's review and alice's review after the merge are left out, so
	// the first review is bob's, an hour after the pull request opened.
	if stats.Touches.Reviews != 2 || stats.Cycle.Reviewed != 1 || *stats.Cycle.ToReview.Median != time.Hour.Milliseconds() {
		t.Fatalf("cycle = %+v, touches = %+v", stats.Cycle, stats.Touches)
	}
}

func TestAPRMergedByTheRunRecordsItsReviews(t *testing.T) {
	e := newEngine(t)
	opened := time.Now().UTC().Add(-time.Hour)
	fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) {
		return &forge.PR{Number: 42, Merged: true, ChangedAt: time.Now().UTC(), OpenedAt: opened}, nil
	}
	fakeForge(e).SetReviews("owner/repo", 42, reviewsAt(opened)...)
	newJob(t, e, "api")
	request := assignRun(t, e)
	if err := e.Complete(t.Context(), request.RunID, succeed("no_change", "Merged")); err != nil {
		t.Fatal(err)
	}
	stats, err := insights.New(e.Store, e.Runs).Stats(t.Context(), 7, "")
	if err != nil {
		t.Fatal(err)
	}
	if stats.Cycle.Merged != 1 || stats.Cycle.Reviewed != 1 || stats.Touches.Reviews != 1 || stats.PRs.Opened != 1 {
		t.Fatalf("cycle = %+v, touches = %+v, prs = %+v", stats.Cycle, stats.Touches, stats.PRs)
	}
}

func TestAMergedPRWaitsWhenItsReviewsCannotBeRead(t *testing.T) {
	e, github, job := jobWithOpenPR(t)
	fakeForge(e).ReviewsFunc = func(context.Context, forge.RepoRef, int) ([]forge.Review, error) {
		return nil, errors.New("rate limited")
	}
	github.pr = forge.PR{Number: 42, Merged: true}
	if _, err := e.Advance(t.Context(), job.ID); err == nil || !strings.Contains(err.Error(), "rate limited") {
		t.Fatalf("err = %v", err)
	}
	if got := jobOf(t, e, job.ID); got.State != jobs.PRReady {
		t.Fatalf("the job moved on without its reviews: %+v", got)
	}
}

func TestFailedJobWithOpenPRMergedByHumanTransitionsToDone(t *testing.T) {
	e, pull, job := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted})
	github := &githubPRs{pr: forge.PR{Number: 42}}
	fakeForge(e).FindPRFunc = github.find

	// CI fails, so the job transitions to failed with an open PR.
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckFail, Link: "https://ci.example.test/fail"}}
	checkPRs(t, e)
	if got := jobOf(t, e, job.ID); got.State != jobs.Failed || got.PRState != jobs.PROpen || got.Shipping != "" {
		t.Fatalf("after check failure: %+v", got)
	}

	// Human fixes the branch and merges the PR manually on GitHub.
	now := time.Now().UTC()
	opened, reviewed, merged := now.Add(-3*time.Hour), now.Add(-2*time.Hour), now.Add(-time.Hour)
	var reviewCalls int
	fakeForge(e).ReviewsFunc = func(_ context.Context, repo forge.RepoRef, number int) ([]forge.Review, error) {
		reviewCalls++
		if repo.String() != "owner/repo" || number != 42 {
			t.Errorf("unexpected review lookup %s#%d", repo, number)
		}
		return reviewsAt(reviewed, reviewed), nil
	}
	github.pr = forge.PR{Number: 42, Merged: true, ChangedAt: merged, OpenedAt: opened}
	github.calls = 0

	checkPRs(t, e)
	got := jobOf(t, e, job.ID)
	if got.State != jobs.Done || got.PRState != jobs.PRMerged || got.PRStateAt == nil || !got.PRStateAt.Equal(merged) || got.MergedAt == nil || !got.MergedAt.Equal(merged) {
		t.Fatalf("after manual merge: %+v", got)
	}
	if reviewCalls != 1 {
		t.Fatalf("reviewCalls = %d, want 1", reviewCalls)
	}
	stats, err := insights.New(e.Store, e.Runs).Stats(t.Context(), 7, "")
	if err != nil {
		t.Fatal(err)
	}
	if stats.Cycle.Merged != 1 || stats.Cycle.Reviewed != 1 || stats.Touches.Reviews != 2 {
		t.Fatalf("stats: cycle = %+v, touches = %+v", stats.Cycle, stats.Touches)
	}

	// Polling stops once the PR is merged.
	calls := github.calls
	checkPRs(t, e)
	if github.calls != calls {
		t.Fatalf("merged PR on formerly failed job was checked again: %d -> %d", calls, github.calls)
	}
	open, err := e.Store.JobsWithOpenPRs(t.Context())
	if err != nil || len(open) != 0 {
		t.Fatalf("JobsWithOpenPRs() = %+v, err = %v", open, err)
	}
}

func TestFailedJobWithOpenPRClosedByHumanStaysFailed(t *testing.T) {
	e, pull, job := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted})
	github := &githubPRs{pr: forge.PR{Number: 42}}
	fakeForge(e).FindPRFunc = github.find

	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckFail}}
	checkPRs(t, e)
	if got := jobOf(t, e, job.ID); got.State != jobs.Failed || got.PRState != jobs.PROpen {
		t.Fatalf("after check failure: %+v", got)
	}

	closed := time.Date(2026, 11, 26, 11, 0, 0, 0, time.UTC)
	github.pr = forge.PR{Number: 42, Closed: true, ChangedAt: closed}
	github.calls = 0

	checkPRs(t, e)
	got := jobOf(t, e, job.ID)
	if got.State != jobs.Failed || got.PRState != jobs.PRClosed || got.PRStateAt == nil || !got.PRStateAt.Equal(closed) || got.MergedAt != nil {
		t.Fatalf("after manual close: %+v", got)
	}

	// Polling stops once the PR is closed.
	calls := github.calls
	checkPRs(t, e)
	if github.calls != calls {
		t.Fatalf("closed PR on failed job was checked again: %d -> %d", calls, github.calls)
	}
	open, err := e.Store.JobsWithOpenPRs(t.Context())
	if err != nil || len(open) != 0 {
		t.Fatalf("JobsWithOpenPRs() = %+v, err = %v", open, err)
	}
}

func TestCancelledJobWithOpenPRReconcilesMergedAndClosedWithoutAutoMerge(t *testing.T) {
	for name, outcome := range map[string]struct {
		pr        forge.PR
		wantState jobs.PRState
		wantMerge bool
	}{
		"merged": {
			pr:        forge.PR{Number: 42, Merged: true, ChangedAt: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)},
			wantState: jobs.PRMerged,
			wantMerge: true,
		},
		"closed": {
			pr:        forge.PR{Number: 42, Closed: true, ChangedAt: time.Date(2026, 11, 26, 12, 5, 0, 0, time.UTC)},
			wantState: jobs.PRClosed,
			wantMerge: false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, pull, job := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted})
			github := &githubPRs{pr: forge.PR{Number: 42}}
			fakeForge(e).FindPRFunc = github.find
			pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}

			if _, err := e.Store.Cancel(t.Context(), job.ID, "alice"); err != nil {
				t.Fatal(err)
			}

			// While still open, a look at it does not auto-merge or call PullRequests.
			checkPRs(t, e)
			if pull.Looks != 0 || len(pull.Merged) != 0 || pull.Updated != 0 {
				t.Fatalf("cancelled job touched ship client: looks=%d merged=%v updated=%d", pull.Looks, pull.Merged, pull.Updated)
			}

			github.pr = outcome.pr
			github.calls = 0
			checkPRs(t, e)

			got := jobOf(t, e, job.ID)
			if got.State != jobs.Cancelled || got.PRState != outcome.wantState || got.PRStateAt == nil || !got.PRStateAt.Equal(outcome.pr.ChangedAt) || (got.MergedAt != nil) != outcome.wantMerge {
				t.Fatalf("after %s: %+v", name, got)
			}
			if outcome.wantMerge && !got.MergedAt.Equal(outcome.pr.ChangedAt) {
				t.Fatalf("merged_at = %v, want %v", got.MergedAt, outcome.pr.ChangedAt)
			}
			if pull.Looks != 0 || len(pull.Merged) != 0 || pull.Updated != 0 {
				t.Fatalf("cancelled job touched ship client after settle: looks=%d merged=%v updated=%d", pull.Looks, pull.Merged, pull.Updated)
			}

			// Polling stops once settled.
			calls := github.calls
			advance(t, e, job.ID)
			if github.calls != calls {
				t.Fatalf("settled PR on cancelled job was checked again: %d -> %d", calls, github.calls)
			}
		})
	}
}

func TestFailedAndCancelledJobsWithOpenPRNeverRunShipOrSteward(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, e *Engine, pull *forgetest.Pull, job jobstore.Job)
		want  jobs.State
	}{
		{
			name: "failed",
			setup: func(t *testing.T, e *Engine, pull *forgetest.Pull, job jobstore.Job) {
				pull.Checks = []forge.Check{{Name: "test", State: forge.CheckFail}}
				checkPRs(t, e)
				if got := jobOf(t, e, job.ID); got.State != jobs.Failed {
					t.Fatalf("setup failed: got state %s", got.State)
				}
			},
			want: jobs.Failed,
		},
		{
			name: "cancelled",
			setup: func(t *testing.T, e *Engine, _ *forgetest.Pull, job jobstore.Job) {
				if _, err := e.Store.Cancel(t.Context(), job.ID, "alice"); err != nil {
					t.Fatal(err)
				}
			},
			want: jobs.Cancelled,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, pull, job := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted})
			github := &githubPRs{pr: forge.PR{Number: 42}}
			fakeForge(e).FindPRFunc = github.find

			tc.setup(t, e, pull, job)

			// Enable PR Steward and set up conditions that would trigger Merge,
			// UpdateBranch, and Steward on a pr_ready job.
			e.StewardRetries = 2
			github.calls = 0
			pull.Looks = 0
			pull.Merged = nil
			pull.Updated = 0
			pull.PR.MergeState = forge.MergeBehind
			pull.Checks = []forge.Check{{Name: "test", State: forge.CheckFail}}

			checkPRs(t, e)
			if github.calls != 1 {
				t.Fatalf("FindPR calls on %s job = %d, want 1", tc.name, github.calls)
			}
			if pull.Looks != 0 || len(pull.Merged) != 0 || pull.Updated != 0 {
				t.Fatalf("ship client called on %s job: looks=%d merged=%v updated=%d", tc.name, pull.Looks, pull.Merged, pull.Updated)
			}
			got := jobOf(t, e, job.ID)
			if got.State != tc.want || got.PRState != jobs.PROpen || got.Retried[jobs.ChecksFailed] != 0 {
				t.Fatalf("after a look on %s job: %+v", tc.name, got)
			}

			// Also verify with passing/clean checks (would auto-merge on pr_ready).
			pull.PR.MergeState = forge.MergeReady
			pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
			checkPRs(t, e)
			if github.calls != 2 {
				t.Fatalf("FindPR calls on %s job = %d, want 2", tc.name, github.calls)
			}
			if pull.Looks != 0 || len(pull.Merged) != 0 || pull.Updated != 0 {
				t.Fatalf("ship client called on %s job with green checks: looks=%d merged=%v updated=%d", tc.name, pull.Looks, pull.Merged, pull.Updated)
			}
			got = jobOf(t, e, job.ID)
			if got.State != tc.want || got.PRState != jobs.PROpen || got.Retried[jobs.ChecksFailed] != 0 {
				t.Fatalf("after a second look on %s job: %+v", tc.name, got)
			}
		})
	}
}

func TestFailedRerunAfterMergedPRDoesNotReattachHistoricalPR(t *testing.T) {
	e, github, job := jobWithOpenPR(t)

	// The first run's PR #42 merges.
	merged := time.Date(2026, 11, 20, 10, 30, 0, 0, time.UTC)
	github.pr = forge.PR{Number: 42, Merged: true, ChangedAt: merged, OpenedAt: merged.Add(-time.Hour)}
	checkPRs(t, e)
	if got := jobOf(t, e, job.ID); got.State != jobs.Done || got.PRNumber != 42 || got.PRState != jobs.PRMerged {
		t.Fatalf("after merge: %+v", got)
	}

	// Rerun the job after PR #42 merged; the rerun fails without opening a new PR.
	// FindPR still falls back to historical merged PR #42 on the reused branch.
	if _, err := e.Store.Rerun(t.Context(), job.ID, "alice"); err != nil {
		t.Fatal(err)
	}
	var reviewCalls int
	fakeForge(e).ReviewsFunc = func(context.Context, forge.RepoRef, int) ([]forge.Review, error) {
		reviewCalls++
		return reviewsAt(time.Now().UTC().Add(-time.Hour)), nil
	}
	req := assignRun(t, e)
	if err := e.Complete(t.Context(), req.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "tests failed"}); err != nil {
		t.Fatal(err)
	}

	got := jobOf(t, e, job.ID)
	if got.State != jobs.Failed || got.PRNumber != 0 || got.PRState != "" || got.MergedAt != nil {
		t.Fatalf("after failed rerun: %+v", got)
	}
	if reviewCalls != 0 {
		t.Fatalf("reviewCalls = %d, want 0", reviewCalls)
	}

	// A later step of the job keeps it failed with pr_number == 0.
	github.calls = 0
	advance(t, e, job.ID)
	got = jobOf(t, e, job.ID)
	if got.State != jobs.Failed || got.PRNumber != 0 || got.PRState != "" || got.MergedAt != nil {
		t.Fatalf("after a step: %+v", got)
	}
	if github.calls != 0 {
		t.Fatalf("a step queried GitHub %d times for failed rerun with no PR, want 0", github.calls)
	}
}

func TestNoChangeReplyAfterClosedOrMergedPRDoesNotReattachHistoricalPR(t *testing.T) {
	for _, tc := range []struct {
		name string
		pr   forge.PR
	}{
		{
			name: "closed",
			pr:   forge.PR{Number: 42, Closed: true, ChangedAt: time.Date(2026, 11, 20, 10, 30, 0, 0, time.UTC)},
		},
		{
			name: "merged",
			pr:   forge.PR{Number: 42, Merged: true, ChangedAt: time.Date(2026, 11, 20, 10, 30, 0, 0, time.UTC)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEngine(t)
			github := &githubPRs{pr: forge.PR{Number: 42}}
			fakeForge(e).FindPRFunc = github.find

			// Use an issue job so FirstPR would post a GitHub comment if triggered.
			job := newIssueJob(t, e)
			prReady(t, e, job)

			// First PR closes or merges.
			github.pr = tc.pr
			checkPRs(t, e)
			beforeMsgs := messages(t, e, job.ID)
			if len(beforeMsgs) != 2 || beforeMsgs[1] != "Opened a PR: https://github.com/owner/repo/pull/42" {
				t.Fatalf("initial messages = %q", beforeMsgs)
			}

			// Reply to the job; the rerun finishes no_change without opening a new PR.
			if _, err := e.Store.Reply(t.Context(), job.ID, "alice", []jobs.Comment{{Body: "Please double-check this."}}); err != nil {
				t.Fatal(err)
			}
			var reviewCalls int
			fakeForge(e).ReviewsFunc = func(context.Context, forge.RepoRef, int) ([]forge.Review, error) {
				reviewCalls++
				return reviewsAt(time.Now().UTC().Add(-time.Hour)), nil
			}
			req := assignRun(t, e)
			if err := e.Complete(t.Context(), req.RunID, succeed(runnerv1.OutcomeNoChange, "Nothing to change")); err != nil {
				t.Fatal(err)
			}

			got := jobOf(t, e, job.ID)
			if got.State != jobs.Done || got.PRNumber != 0 || got.PRState != "" || got.MergedAt != nil {
				t.Fatalf("after no_change reply: %+v", got)
			}
			if reviewCalls != 0 {
				t.Fatalf("reviewCalls = %d, want 0", reviewCalls)
			}

			// No duplicate FirstPR message should be emitted; only the no_change summary.
			afterMsgs := messages(t, e, job.ID)
			if len(afterMsgs) != len(beforeMsgs)+1 || afterMsgs[len(afterMsgs)-1] != "Nothing to change" {
				t.Fatalf("messages = %q, want one new summary message after %q", afterMsgs, beforeMsgs)
			}

			// The rerun's stored report must remain no_change (not relabelled to merged).
			runList, err := e.Runs.ForJob(t.Context(), job.ID)
			if err != nil || len(runList) != 2 || runList[1].Report == nil || runList[1].Report.Outcome != runnerv1.OutcomeNoChange {
				t.Fatalf("runs = %+v, err = %v", runList, err)
			}

			// A step of the finished job leaves it untouched.
			github.calls = 0
			advance(t, e, job.ID)
			got = jobOf(t, e, job.ID)
			if got.State != jobs.Done || got.PRNumber != 0 || got.PRState != "" || got.MergedAt != nil {
				t.Fatalf("after a step: %+v", got)
			}
		})
	}
}

func TestRerunAfterEndedPRHandlesNewPRAndMultipleReruns(t *testing.T) {
	t.Run("opens new open PR", func(t *testing.T) {
		e := newEngine(t)
		github := &githubPRs{pr: forge.PR{Number: 42}}
		fakeForge(e).FindPRFunc = github.find
		job := newIssueJob(t, e)
		prReady(t, e, job)

		github.pr = forge.PR{Number: 42, Merged: true, ChangedAt: time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)}
		checkPRs(t, e)

		if _, err := e.Store.Rerun(t.Context(), job.ID, "alice"); err != nil {
			t.Fatal(err)
		}
		github.pr = forge.PR{Number: 43}
		prReady(t, e, job)

		got := jobOf(t, e, job.ID)
		if got.State != jobs.PRReady || got.PRNumber != 43 || got.PRState != jobs.PROpen {
			t.Fatalf("after new PR: %+v", got)
		}
		all := messages(t, e, job.ID)
		if len(all) != 3 || all[2] != "Opened a PR: https://github.com/owner/repo/pull/43" {
			t.Fatalf("messages = %q", all)
		}
	})

	t.Run("opens and merges new PR in same run", func(t *testing.T) {
		e, github, job := jobWithOpenPR(t)
		firstMerged := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
		github.pr = forge.PR{Number: 42, Merged: true, ChangedAt: firstMerged}
		checkPRs(t, e)

		if _, err := e.Store.Rerun(t.Context(), job.ID, "alice"); err != nil {
			t.Fatal(err)
		}
		secondMerged := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
		github.pr = forge.PR{Number: 43, Merged: true, ChangedAt: secondMerged, OpenedAt: secondMerged.Add(-time.Hour)}
		var reviewedPR int
		fakeForge(e).ReviewsFunc = func(_ context.Context, _ forge.RepoRef, number int) ([]forge.Review, error) {
			reviewedPR = number
			return reviewsAt(secondMerged.Add(-time.Minute)), nil
		}
		req := assignRun(t, e)
		if err := e.Complete(t.Context(), req.RunID, succeed(runnerv1.OutcomeNoChange, "Merged #43")); err != nil {
			t.Fatal(err)
		}
		got := jobOf(t, e, job.ID)
		if got.State != jobs.Done || got.PRNumber != 43 || got.PRState != jobs.PRMerged || got.MergedAt == nil || !got.MergedAt.Equal(secondMerged) {
			t.Fatalf("after new merged PR: %+v", got)
		}
		if reviewedPR != 43 {
			t.Fatalf("reviewedPR = %d, want 43", reviewedPR)
		}
	})

	t.Run("failed rerun that opens new open PR keeps watching new PR", func(t *testing.T) {
		e, github, job := jobWithOpenPR(t)
		github.pr = forge.PR{Number: 42, Merged: true, ChangedAt: time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)}
		checkPRs(t, e)

		if _, err := e.Store.Rerun(t.Context(), job.ID, "alice"); err != nil {
			t.Fatal(err)
		}
		github.pr = forge.PR{Number: 43}
		req := assignRun(t, e)
		if err := e.Complete(t.Context(), req.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "ci failed"}); err != nil {
			t.Fatal(err)
		}
		got := jobOf(t, e, job.ID)
		if got.State != jobs.Failed || got.PRNumber != 43 {
			t.Fatalf("after failed rerun with new open PR: %+v", got)
		}
		merged := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
		github.pr = forge.PR{Number: 43, Merged: true, ChangedAt: merged}
		checkPRs(t, e)
		got = jobOf(t, e, job.ID)
		if got.State != jobs.Done || got.PRNumber != 43 || got.PRState != jobs.PRMerged {
			t.Fatalf("after human merged #43: %+v", got)
		}
	})

	t.Run("multiple consecutive reruns without new PR never reattach historical PR", func(t *testing.T) {
		e, github, job := jobWithOpenPR(t)
		github.pr = forge.PR{Number: 42, Merged: true, ChangedAt: time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)}
		checkPRs(t, e)

		// First rerun fails without opening a PR.
		if _, err := e.Store.Rerun(t.Context(), job.ID, "alice"); err != nil {
			t.Fatal(err)
		}
		req := assignRun(t, e)
		if err := e.Complete(t.Context(), req.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "boom"}); err != nil {
			t.Fatal(err)
		}
		if got := jobOf(t, e, job.ID); got.State != jobs.Failed || got.PRNumber != 0 {
			t.Fatalf("after first rerun: %+v", got)
		}

		// Second rerun finishes no_change without opening a PR.
		if _, err := e.Store.Rerun(t.Context(), job.ID, "alice"); err != nil {
			t.Fatal(err)
		}
		req = assignRun(t, e)
		if err := e.Complete(t.Context(), req.RunID, succeed(runnerv1.OutcomeNoChange, "Still nothing")); err != nil {
			t.Fatal(err)
		}
		got := jobOf(t, e, job.ID)
		if got.State != jobs.Done || got.PRNumber != 0 || got.PRState != "" || got.MergedAt != nil {
			t.Fatalf("after second rerun: %+v", got)
		}
	})

	t.Run("reopened closed PR is attached and can later merge", func(t *testing.T) {
		e, github, job := jobWithOpenPR(t)
		github.pr = forge.PR{Number: 42, Closed: true, ChangedAt: time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)}
		checkPRs(t, e)

		if _, err := e.Store.Rerun(t.Context(), job.ID, "alice"); err != nil {
			t.Fatal(err)
		}
		// Someone reopens PR #42 on GitHub before the rerun completes.
		github.pr = forge.PR{Number: 42}
		prReady(t, e, job)
		if got := jobOf(t, e, job.ID); got.State != jobs.PRReady || got.PRNumber != 42 || got.PRState != jobs.PROpen {
			t.Fatalf("after reopened PR: %+v", got)
		}

		// Replying while #42 is open keeps it attached; merging during the run records it.
		if _, err := e.Store.Reply(t.Context(), job.ID, "alice", []jobs.Comment{{Body: "Merge it"}}); err != nil {
			t.Fatal(err)
		}
		merged := time.Date(2026, 11, 21, 14, 0, 0, 0, time.UTC)
		github.pr = forge.PR{Number: 42, Merged: true, ChangedAt: merged}
		req := assignRun(t, e)
		if err := e.Complete(t.Context(), req.RunID, succeed(runnerv1.OutcomeNoChange, "Merged reopened PR")); err != nil {
			t.Fatal(err)
		}
		got := jobOf(t, e, job.ID)
		if got.State != jobs.Done || got.PRNumber != 42 || got.PRState != jobs.PRMerged || got.MergedAt == nil || !got.MergedAt.Equal(merged) {
			t.Fatalf("after merging reopened PR: %+v", got)
		}
	})
}
