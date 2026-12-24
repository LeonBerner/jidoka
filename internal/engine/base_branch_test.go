package engine_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

func TestPRStewardTargetsCustomBaseBranch(t *testing.T) {
	for _, tc := range []struct {
		name       string
		mergeState forge.MergeState
		checks     []forge.Check
		updateErr  error
	}{
		{
			name:       "failing check",
			mergeState: forge.MergeReady,
			checks:     []forge.Check{{Name: "ci", State: forge.CheckFail, Link: "https://ci.example.test/1"}},
		},
		{
			name:       "DIRTY merge conflict",
			mergeState: forge.MergeConflicting,
			checks:     []forge.Check{{Name: "ci", State: forge.CheckPending}},
		},
		{
			name:       "UpdateBranch conflict",
			mergeState: forge.MergeBehind,
			checks:     []forge.Check{{Name: "ci", State: forge.CheckPass}},
			updateErr:  forge.Classify(forge.Conflict, errors.New("merge conflict between base and head")),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newMergingEngine(t)
			setAutoMerge(e, "owner/repo", true)
			setStewardRetries(e, 2)
			pull := &forgetest.Pull{
				PR:     forge.PullRequest{Number: 42, URL: "https://github.com/owner/repo/pull/42", State: forge.PROpen, MergeState: tc.mergeState, HeadSHA: "sha1"},
				Checks: tc.checks,
			}
			fakeForge(e).FindPRFunc = func(_ context.Context, _ forge.RepoRef, _, _ string) (*forge.PR, error) {
				return &forge.PR{Number: 42}, nil
			}
			fakeForge(e).SetPull("owner/repo", pull)
			log := &bytes.Buffer{}
			e.Log = log

			job := newJob(t, e, jobstore.NewJob{
				Source:     "run",
				BaseBranch: "release/1.2",
				Title:      "Ship fix",
				Body:       "Ship fix",
				SourceKey:  "run:steward-custom-" + tc.name,
			})
			firstRun := assignRun(t, e)
			if firstRun.BaseBranch != "release/1.2" {
				t.Fatalf("firstRun.BaseBranch = %q, want release/1.2", firstRun.BaseBranch)
			}
			completion := succeed(runnerv1.OutcomeNoChange, "Opened PR")
			completion.Ship = &runnerv1.Ship{Verdict: ship.Accepted, Head: "sha1"}
			gate := handOver(t, e, firstRun, completion)
			if gate.BaseBranch != "release/1.2" {
				t.Fatalf("the merge gate run's BaseBranch = %q, want release/1.2", gate.BaseBranch)
			}
			// Only a run after the job recorded its pull request gets the number.
			if firstRun.PullRequest != 0 || gate.PullRequest != 42 {
				t.Fatalf("the runs got pull requests #%d and #%d, want none and #42", firstRun.PullRequest, gate.PullRequest)
			}

			pull.UpdateErr = tc.updateErr
			checkPRs(t, e)

			got := jobOf(t, e, job.ID)
			if got.State != jobs.Working || got.Retried[jobs.ChecksFailed] != 1 {
				t.Fatalf("job after steward requeue = %+v", got)
			}

			stewardRun := assignRun(t, e)
			if stewardRun.BaseBranch != "release/1.2" {
				t.Fatalf("stewardRun.BaseBranch = %q, want release/1.2", stewardRun.BaseBranch)
			}
			if !strings.Contains(stewardRun.Prompt, "origin/release/1.2") || !strings.Contains(stewardRun.Prompt, "release/1.2") {
				t.Fatalf("steward prompt must reference custom base ref origin/release/1.2:\n%s", stewardRun.Prompt)
			}
			if strings.Contains(stewardRun.Prompt, "origin/HEAD") || strings.Contains(stewardRun.Prompt, "rebase onto main") {
				t.Fatalf("steward prompt must not hardcode origin/HEAD or main:\n%s", stewardRun.Prompt)
			}
		})
	}
}
