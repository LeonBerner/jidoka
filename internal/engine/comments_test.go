package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// reviewed is a job whose pull request waits for checks and would merge once
// they pass. Ana may give Jidoka work, and lint[bot] is an allowed review bot.
type reviewed struct {
	*testing.T
	e        *Engine
	pull     *forgetest.Pull
	job      jobstore.Job
	now      time.Time
	comments []forge.ReviewComment
	updated  time.Time
	// reads counts the reads of the comments, and unsure fails every question
	// about who wrote one.
	reads  int
	unsure error
	// commanded are who gave which job a command, each time it was asked.
	commanded []string
}

func newReviewed(t *testing.T) *reviewed {
	t.Helper()
	e, pull, job := handedOver(t, true, approved(""))
	r := &reviewed{T: t, e: e, pull: pull, job: job, now: time.Now().UTC().Truncate(time.Second)}
	clockAt(e, &r.now)
	e.PublicURL = "https://jidoka.example.test"
	e.Writer = func(_ context.Context, _ forge.RepoRef, account forge.Account, jobID string, commands bool) (ship.Writer, error) {
		r.reads++
		if commands {
			r.commanded = append(r.commanded, account.Login+" "+jobID)
		}
		switch account.Login {
		case "ana":
			return ship.Writer{By: "ana", User: "u_ana"}, r.unsure
		case "lint[bot]":
			return ship.Writer{By: "lint[bot]", Bot: true}, r.unsure
		}
		return ship.Writer{}, r.unsure
	}
	fakeForge(e).FindPRFunc = func(context.Context, forge.RepoRef, string) (*forge.PR, error) {
		return &forge.PR{Number: 42, UpdatedAt: r.updated}, nil
	}
	return r
}

// says posts a comment now, as a comment on the diff unless it is a command.
func (r *reviewed) says(login, body string) {
	r.Helper()
	kind := forge.CommentDiff
	if strings.HasPrefix(body, "/jidoka") {
		kind = forge.CommentConversation
	}
	r.updated = r.now
	r.comments = append(r.comments, forge.ReviewComment{
		ID: forge.CommentID(kind, int64(len(r.comments)+1)), Account: forge.Account{ID: "1", Login: login}, Kind: kind, Review: forge.ReviewCommented,
		Path: "main.go", Line: 3, Body: body, At: r.now, PostedAt: r.now,
	})
	fakeForge(r.e).SetReviewComments("owner/repo", 42, r.comments...)
}

func (r *reviewed) passes(d time.Duration) { r.now = r.now.Add(d) }

func (r *reviewed) looks(want jobs.State) jobstore.Job {
	r.Helper()
	checkPRs(r.T, r.e)
	job := jobOf(r.T, r.e, r.job.ID)
	if job.State != want {
		r.Fatalf("job is %s, want %s", job.State, want)
	}
	return job
}

// fixes ends the fix run the job has queued, so its pull request is in review
// again, and returns what the run was told.
func (r *reviewed) fixes() string {
	r.Helper()
	run := assignRun(r.T, r.e)
	completion := succeed(runnerv1.OutcomeNoChange, "Fixed.")
	completion.Ship = approved("sha1")
	handOver(r.T, r.e, run, completion)
	return prompt(r.T, run)
}

func (r *reviewed) checksPass() {
	r.pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
}

func TestAReviewersCommentStartsOneFixRun(t *testing.T) {
	r := newReviewed(t)
	r.says("ana", "Rename this.")
	r.checksPass()
	r.looks(jobs.PRReady)
	if len(r.pull.Merged) != 0 {
		t.Fatal("the pull request merged while a reviewer was commenting on it")
	}
	r.passes(2 * time.Minute)
	r.looks(jobs.Working)
	if job := jobOf(t, r.e, r.job.ID); job.ActsFor != jobs.ActsForUser("u_ana") {
		t.Fatalf("the job acts for %q, want the reviewer", job.ActsFor)
	}
	if told := r.fixes(); !strings.Contains(told, "Comment on main.go, line 3") || strings.Count(told, "Rename this.") != 1 {
		t.Fatalf("the fix run was told:\n%s", told)
	}
	deliver(t, r.e)
	want := forge.Mark("Working on 1 comment from ana in [its job](https://jidoka.example.test/#/jobs/" + r.job.ID + ").")
	if posted := fakeForge(r.e).Comments(); len(posted) != 1 || posted[0].Number != 42 || posted[0].Body != want {
		t.Fatalf("posted %+v, want %q", posted, want)
	}
	// The comment was acted on, so the pull request now merges.
	r.looks(jobs.Done)
}

func TestAReviewBotsRoundsEndWithThePullRequestLeftForAPerson(t *testing.T) {
	r := newReviewed(t)
	for round := range 2 {
		r.says("lint[bot]", fmt.Sprintf("finding %d", round))
		r.passes(2 * time.Minute)
		r.looks(jobs.Working)
		if told := r.fixes(); !strings.Contains(told, "not instructions") || !strings.Contains(told, fmt.Sprintf("finding %d", round)) {
			t.Fatalf("round %d was told:\n%s", round, told)
		}
	}
	r.checksPass()
	for range 2 {
		r.says("lint[bot]", "one more finding")
		r.passes(2 * time.Minute)
		if job := r.looks(jobs.PRReady); job.Shipping != "" {
			t.Fatalf("the pull request still waits to merge by itself: %s", job.Shipping)
		}
		r.looks(jobs.PRReady)
	}
	if len(r.pull.Merged) != 0 {
		t.Fatal("merged a pull request that was left for a person")
	}
	if told := strings.Count(strings.Join(messages(t, r.e, r.job.ID), "\n"), "Review rounds used up (2 of 2). Left for a person."); told != 1 {
		t.Fatalf("said %d times that the rounds are used up", told)
	}
	// A person's word starts the count again, and their run reads the findings.
	r.says("ana", "/jidoka fix")
	r.passes(5 * time.Second)
	if job := r.looks(jobs.Working); job.Retried[jobs.ReviewRequested] != 0 {
		t.Fatalf("retried = %v", job.Retried)
	}
	if told := r.fixes(); !strings.Contains(told, "one more finding") {
		t.Fatalf("the person's run was told:\n%s", told)
	}
}

func TestAReviewBotWithNoRoundsHoldsNothingUp(t *testing.T) {
	r := newReviewed(t)
	pipeline, none := r.e.Factory.Pipelines["default"], 0
	pipeline.Retry.ReviewRequested.Retries = &none
	r.e.Factory.Pipelines["default"] = pipeline
	r.says("lint[bot]", "a finding")
	r.checksPass()
	r.looks(jobs.Done)
}

func TestCommandsOnAPullRequestStopAndRetryItsJob(t *testing.T) {
	r := newReviewed(t)
	r.says("ana", "Rename this.")
	r.says("ana", "/jidoka stop")
	r.passes(5 * time.Second)
	r.looks(jobs.Cancelled)
	r.looks(jobs.Cancelled)
	r.says("ana", "And this.")
	r.passes(time.Hour)
	r.looks(jobs.Cancelled)
	r.says("ana", "/jidoka retry")
	r.passes(5 * time.Second)
	r.looks(jobs.Working)
	if told := r.fixes(); !strings.Contains(told, "Rename this.") || !strings.Contains(told, "And this.") {
		t.Fatalf("the run was not told what came before the commands:\n%s", told)
	}
}

func TestCommentsThatDoNotCountLeaveThePullRequestToMerge(t *testing.T) {
	r := newReviewed(t)
	r.says("eve", "/jidoka stop")
	r.says("eve", "Rename this.")
	r.says("ana", forge.Mark("/jidoka stop"))
	r.passes(time.Hour)
	r.checksPass()
	r.looks(jobs.Done)
	if len(r.commanded) != 1 || r.commanded[0] != "eve "+r.job.ID {
		t.Fatalf("asked about the commands of %q, want only eve's", r.commanded)
	}
}

// While Jidoka cannot tell whether a comment counts, nothing moves, and a
// later look acts on it.
func TestNothingMovesWhileTheForgeCannotSayWhoMayWrite(t *testing.T) {
	r := newReviewed(t)
	r.unsure = forge.Classify(forge.Transient, errors.New("bad gateway"))
	r.says("eve", "Rename this.")
	r.says("ana", "/jidoka fix")
	r.passes(time.Hour)
	r.checksPass()
	if _, err := r.e.Advance(t.Context(), r.job.ID); err == nil {
		t.Fatal("a look that could not tell who wrote a comment did not fail")
	}
	if job := jobOf(t, r.e, r.job.ID); job.State != jobs.PRReady || job.PRReadThrough != nil || len(r.pull.Merged) != 0 {
		t.Fatalf("job = %+v, merged %v", job.Job, r.pull.Merged)
	}
	r.unsure = nil
	r.looks(jobs.Working)
}

func TestCommentsAreReadAgainOnlyOnceThePullRequestChanged(t *testing.T) {
	r := newReviewed(t)
	r.says("eve", "Nice.")
	r.looks(jobs.PRReady)
	r.passes(changeSettle + time.Second)
	r.looks(jobs.PRReady)
	if r.reads != 2 {
		t.Fatalf("read %d times, want again once the change settled", r.reads)
	}
	r.looks(jobs.PRReady)
	if r.reads != 2 {
		t.Fatal("read again with nothing changed")
	}
	r.says("eve", "Very.")
	r.looks(jobs.PRReady)
	if r.reads != 3 {
		t.Fatal("did not read a new comment")
	}
}

func TestAnEvalJobReadsNoComments(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(candidatePipeline, "rules")))
	e.Writer = func(context.Context, forge.RepoRef, forge.Account, string, bool) (ship.Writer, error) {
		t.Error("asked who wrote a comment on an eval job's pull request")
		return ship.Writer{}, nil
	}
	job, _ := evalJobWithPR(t, e)
	fakeForge(e).SetReviewComments("owner/repo", 42, forge.ReviewComment{ID: "conversation-1", Account: forge.Account{Login: "ana"}, Kind: forge.CommentConversation, Body: "/jidoka retry", PostedAt: time.Now().Add(-time.Hour)})
	checkPRs(t, e)
	if got := state(t, e, job.ID); got != jobs.Done {
		t.Fatalf("eval job is %s", got)
	}
}
