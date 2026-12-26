package jobstore

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/jobstest"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/runs"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
)

func TestCheckpointPersistAndRerunFromStep(t *testing.T) {
	store := openStore(t)

	job, _, err := store.CreateJob(t.Context(), record.NewJob{
		Source:    "api",
		Repo:      "owner/repo",
		Title:     "Fix bug",
		Body:      "Please fix it",
		Agent:     "default",
		CreatedBy: "alice",
		SourceKey: "api:1",
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := store.LatestCheckpoint(t.Context(), job.ID); !errors.Is(err, jobs.ErrNoCheckpoint) {
		t.Fatalf("LatestCheckpoint = %v, want jobs.ErrNoCheckpoint", err)
	}

	run1, err := store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	claim1, err := store.ClaimRun(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, store.now().Add(60_000_000_000), nil, nil)
	if err != nil || claim1 == nil || claim1.Run.ID != run1.ID {
		t.Fatalf("claim1 = %+v, err = %v", claim1, err)
	}

	wantCP := &runnerv1.Checkpoint{
		FailedStep:   "review",
		HeadSHA:      "abc123",
		BaseRef:      "origin/HEAD",
		BaseSHA:      "000base123",
		Patch:        []byte("patch-bytes"),
		Worktree:     []byte("worktree-bytes"),
		Tree:         "def456",
		ControlFiles: map[string]string{"assumptions.md": "note\n", "review.json": `{"verdict":"revision_needed"}`, "spec.md": "# Spec\n"},

		Start:          &runnerv1.WorkStart{BaseBranch: "main", SHA: "000old123", Behind: 3},
		AllowedSecrets: []string{"5e88"},
	}
	if _, _, err := store.CompleteRun(t.Context(), record.Completion{
		RunID:      run1.ID,
		Status:     runs.Failed,
		FailedStep: "review",
		Checkpoint: wantCP,
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "step", State: "succeeded"},
			{Name: "implement", Kind: "step", State: "succeeded"},
			{Name: "review", Kind: "step", State: "failed", Error: "exit 1"},
		},
	}, failedWith("step review failed").Ending, nil, nil); err != nil {
		t.Fatal(err)
	}

	all, err := store.RunsOf(t.Context(), job.ID)
	if err != nil || len(all) != 1 {
		t.Fatalf("runs = %+v, err = %v", all, err)
	}
	if !all[0].Checkpoint || all[0].FailedStep != "review" {
		t.Fatalf("run1 = %+v", all[0])
	}

	cpRunID, gotCP, err := store.LatestCheckpoint(t.Context(), job.ID)
	if err != nil || cpRunID != run1.ID {
		t.Fatalf("LatestCheckpoint = (%q, %+v, %v)", cpRunID, gotCP, err)
	}
	if !reflect.DeepEqual(gotCP, wantCP) {
		t.Fatalf("checkpoint = %+v, want each field of %+v", gotCP, wantCP)
	}
	if gotCP.FailedStep != wantCP.FailedStep || gotCP.HeadSHA != wantCP.HeadSHA || gotCP.BaseRef != wantCP.BaseRef || gotCP.BaseSHA != wantCP.BaseSHA || string(gotCP.Patch) != string(wantCP.Patch) || string(gotCP.Worktree) != string(wantCP.Worktree) || gotCP.ControlFiles["assumptions.md"] != "note\n" || gotCP.ControlFiles["spec.md"] != "# Spec\n" {
		t.Fatalf("gotCP = %+v, want %+v", gotCP, wantCP)
	}

	if _, err := store.RunAgain(t.Context(), job.ID, "alice", "", record.Again{FromStep: "review", CheckpointRun: "run_read_before"}); !errors.Is(err, jobs.ErrStale) {
		t.Fatalf("a step judged by another run's checkpoint = %v, want %v", err, jobs.ErrStale)
	}
	resumedJob, err := store.RerunFromStep(t.Context(), job.ID, "alice", "", "review")
	if err != nil {
		t.Fatal(err)
	}
	if resumedJob.State != jobs.Working {
		t.Fatalf("resumedJob.State = %q", resumedJob.State)
	}
	if _, err := store.RerunFromStep(t.Context(), job.ID, "alice", "", "review"); !errors.Is(err, jobs.ErrStillWorking) {
		t.Fatalf("expected jobs.ErrStillWorking, got %v", err)
	}

	run2, err := store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if run2.ResumeFromStep != "review" || run2.CheckpointRunID != run1.ID {
		t.Fatalf("run2 = %+v", run2)
	}
	claim2, err := store.ClaimRun(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, store.now().Add(60_000_000_000), nil, nil)
	if err != nil || claim2 == nil || claim2.Run.ResumeFromStep != "review" || claim2.Run.CheckpointRunID != run1.ID {
		t.Fatalf("claim2 = %+v, err = %v", claim2, err)
	}

	if _, _, err := store.CompleteRun(t.Context(), record.Completion{
		RunID:  run2.ID,
		Status: runs.Succeeded,
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "All good"},
	}, jobs.Ending{Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "All good"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.LatestCheckpoint(t.Context(), job.ID); !errors.Is(err, jobs.ErrNoCheckpoint) {
		t.Fatalf("expected jobs.ErrNoCheckpoint after succeeded run, got %v", err)
	}
	if _, err := store.RerunFromStep(t.Context(), job.ID, "alice", "", "review"); !errors.Is(err, jobs.ErrNoCheckpoint) {
		t.Fatalf("expected jobs.ErrNoCheckpoint on RerunFromStep after succeeded run, got %v", err)
	}

	if _, err := store.Rerun(t.Context(), job.ID, "alice", ""); err != nil {
		t.Fatal(err)
	}
	run3, err := store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if run3.ResumeFromStep != "" || run3.CheckpointRunID != "" {
		t.Fatalf("expected full rerun to have no resume state, got %+v", run3)
	}
}

func setupResumedRun(t *testing.T, store *Store, sourceKey string) (record.Job, record.Run, record.Run) {
	t.Helper()
	job, _, err := store.CreateJob(t.Context(), record.NewJob{
		Source:    "api",
		Repo:      "owner/repo",
		Title:     "Fix bug",
		Body:      "Please fix it",
		Agent:     "default",
		CreatedBy: "alice",
		SourceKey: sourceKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	run1, err := store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	claim1, err := store.ClaimRun(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, store.now().Add(60_000_000_000), nil, nil)
	if err != nil || claim1 == nil || claim1.Run.ID != run1.ID {
		t.Fatalf("claim1 = %+v, err = %v", claim1, err)
	}
	if _, _, err := store.CompleteRun(t.Context(), record.Completion{
		RunID:      run1.ID,
		Status:     runs.Failed,
		FailedStep: "review",
		Checkpoint: &runnerv1.Checkpoint{
			FailedStep: "review",
			HeadSHA:    "abc123",
			BaseRef:    "origin/HEAD",
			Patch:      []byte("patch-bytes"),
		},
	}, failedWith("step review failed").Ending, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RerunFromStep(t.Context(), job.ID, "alice", "", "review"); err != nil {
		t.Fatal(err)
	}
	run2, err := store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if run2.ResumeFromStep != "review" || run2.CheckpointRunID != run1.ID {
		t.Fatalf("run2 = %+v, want resume from review/%s", run2, run1.ID)
	}
	claim2, err := store.ClaimRun(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, store.now().Add(60_000_000_000), nil, nil)
	if err != nil || claim2 == nil || claim2.Run.ID != run2.ID {
		t.Fatalf("claim2 = %+v, err = %v", claim2, err)
	}
	return job, run1, claim2.Run
}

func TestResumedRunWithAReplyMidRunClearsCheckpointFields(t *testing.T) {
	store := openStore(t)
	job, _, run2 := setupResumedRun(t, store, "api:resume-mid-input")

	if _, err := store.Reply(t.Context(), job.ID, "bob", "", []jobs.Comment{{Body: "Please also update docs."}}); err != nil {
		t.Fatalf("Reply: %v", err)
	}

	// The resumed run succeeds with a PRReady transition, which jobs.Decide turns
	// into jobs.Working because the reply waits for a run to read it.
	updated, transitioned, err := store.CompleteRun(t.Context(), record.Completion{
		RunID:  run2.ID,
		Status: runs.Succeeded,
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened PR"},
	}, jobs.Ending{Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened PR"}, PR: &jobs.PR{Number: 42}}, nil, nil)
	if err != nil || !transitioned {
		t.Fatalf("CompleteRun = transitioned:%v err:%v", transitioned, err)
	}
	if updated.State != jobs.Working {
		t.Fatalf("updated.State = %q, want %q", updated.State, jobs.Working)
	}

	run3, err := store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if run3.ResumeFromStep != "" || run3.CheckpointRunID != "" {
		t.Fatalf("follow-up run inherited stale checkpoint fields: ResumeFromStep=%q CheckpointRunID=%q", run3.ResumeFromStep, run3.CheckpointRunID)
	}
	claim3, err := store.ClaimRun(t.Context(), "runner-1", []string{runnerv1.StepsHarness}, store.now().Add(60_000_000_000), nil, nil)
	if err != nil || claim3 == nil || claim3.Run.ID != run3.ID {
		t.Fatalf("claim3 = %+v, err = %v", claim3, err)
	}
	if claim3.Run.ResumeFromStep != "" || claim3.Run.CheckpointRunID != "" {
		t.Fatalf("claimed follow-up run inherited stale checkpoint fields: %+v", claim3.Run)
	}
}

func TestResumedRunCheckpointRetentionByCompletionStatus(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     runs.State
		wantRetain bool
	}{
		{name: "succeeded clears", status: runs.Succeeded, wantRetain: false},
		{name: "interrupted retains", status: runs.Cancelled, wantRetain: true},
		{name: "runner stopped retains", status: runs.Cancelled, wantRetain: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := openStore(t)
			job, run1, run2 := setupResumedRun(t, store, "api:status:"+string(tc.status))

			// A run that succeeded leaves its job working when a person replied
			// during the run: the job would be pr_ready, and goes back to work.
			ended := jobstest.EndedAs(jobs.Working)
			if tc.status == runs.Succeeded {
				if _, err := store.Reply(t.Context(), job.ID, "bob", "", []jobs.Comment{{Body: "Follow up"}}); err != nil {
					t.Fatalf("Reply: %v", err)
				}
				ended = jobstest.EndedAs(jobs.PRReady)
			}
			updated, transitioned, err := store.CompleteRun(t.Context(), record.Completion{
				RunID:  run2.ID,
				Status: tc.status,
			}, ended.Ending, nil, nil)
			if err != nil || !transitioned || updated.State != jobs.Working {
				t.Fatalf("CompleteRun = (%+v, %v, %v)", updated, transitioned, err)
			}

			run3, err := store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantRetain {
				if run3.ResumeFromStep != "review" || run3.CheckpointRunID != run1.ID {
					t.Fatalf("run3 = %+v, want retained resume from review/%s", run3, run1.ID)
				}
			} else {
				if run3.ResumeFromStep != "" || run3.CheckpointRunID != "" {
					t.Fatalf("run3 = %+v, want cleared resume fields", run3)
				}
			}
		})
	}

	for _, status := range []runs.State{runs.Failed, runs.TimedOut} {
		t.Run(string(status)+" fails the job and clears where to resume", func(t *testing.T) {
			store := openStore(t)
			job, _, run2 := setupResumedRun(t, store, "api:status:"+string(status))
			updated, transitioned, err := store.CompleteRun(t.Context(), record.Completion{RunID: run2.ID, Status: status}, failedWith("Tests fail.").Ending, nil, nil)
			if err != nil || !transitioned || updated.State != jobs.Failed {
				t.Fatalf("CompleteRun = (%+v, %v, %v)", updated, transitioned, err)
			}
			if updated.ID != job.ID || updated.ResumeFromStep != "" || updated.ResumeCheckpointRun != "" {
				t.Fatalf("resume = (%q, %q), want cleared", updated.ResumeFromStep, updated.ResumeCheckpointRun)
			}
		})
	}

	t.Run("expired lease retains", func(t *testing.T) {
		store := openStore(t)
		now := store.now()
		store.SetClock(func() time.Time { return now })
		job, run1, _ := setupResumedRun(t, store, "api:status:expired")

		now = now.Add(120 * time.Second)
		expired, err := store.ExpiredRuns(t.Context())
		if err != nil || len(expired) != 1 || expired[0].JobID != job.ID {
			t.Fatalf("Expired = (%v, %v), want the run of %s", expired, err, job.ID)
		}
		if _, _, err := store.ExpireLease(t.Context(), expired[0].ID, jobs.Ending{Retry: jobstest.Retrying}); err != nil {
			t.Fatal(err)
		}

		run3, err := store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		if run3.ResumeFromStep != "review" || run3.CheckpointRunID != run1.ID {
			t.Fatalf("run3 = %+v, want retained resume from review/%s", run3, run1.ID)
		}
	})
}
