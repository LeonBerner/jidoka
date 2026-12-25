package controlplane_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func TestLeaderOnlyRetentionPrunerLogsAndProtectsWaitingJobs(t *testing.T) {
	clock := planetest.NewClock(time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC))
	p := planetest.Start(t, planetest.Options{
		Clock:     clock,
		Intervals: controlplane.Intervals{Lease: 20 * time.Millisecond, Retention: 20 * time.Millisecond},
		Factory: planetest.Steps(
			runnerv1.Step{Name: "work", Run: "true"},
			runnerv1.Step{Name: "approve-spec", Gate: &runnerv1.Gate{Message: "Approve?"}},
		),
		Config: func(settings *config.Config) {
			withMetrics("")(settings)
			settings.Server.RetentionDays, settings.Server.CheckpointRetentionDays = new(5), new(2)
		},
	})
	runner := p.NewRunner(t, "runner-1")
	ends := func(key string, completion runnerv1.Completion) (jobID, runID string) {
		t.Helper()
		job := p.StartJob(t, planetest.NewJob(key))
		run := runner.Next(t)
		if ack := runner.SendEvents(t, run.RunID, json.RawMessage(`{"sequence":1,"time":"2026-10-01T10:00:00Z","type":"step.started","message":"name=work"}`)); ack.Error != "" {
			t.Fatal(ack.Error)
		}
		completion.Patch = []byte("patch of " + key)
		runner.Complete(t, run.RunID, completion)
		return job.Id, run.RunID
	}
	failedJob, failedRun := ends("failed", runnerv1.Completion{State: string(runs.Failed), Error: "exit 1", FailedStep: "work", Checkpoint: &runnerv1.Checkpoint{FailedStep: "work", HeadSHA: "aaa", BaseRef: "main", Patch: []byte("cp-old")}})
	waitingJob, waitingRun := ends("waiting", runnerv1.Completion{State: string(runs.Waiting), GateStep: "approve-spec", Checkpoint: &runnerv1.Checkpoint{FailedStep: "approve-spec", HeadSHA: "bbb", BaseRef: "main", Patch: []byte("cp-wait")}})
	kept := func(jobID, runID string) (events int, step string, patch, checkpoint bool) {
		t.Helper()
		_, err := planetest.Call(t, p.Operator.Runs.GetRunPatch, &jidokav1.GetRunPatchRequest{RunId: runID})
		if err != nil && planetest.CodeOf(err) != connect.CodeNotFound {
			t.Fatal(err)
		}
		progress, progressErr := p.Stores.Jobs.RunProgress(t.Context(), runID)
		if progressErr != nil {
			t.Fatal(progressErr)
		}
		listed := planetest.Must(t, p.Operator.Runs.ListRunEvents, &jidokav1.ListRunEventsRequest{RunId: runID})
		return len(listed.Events), progress.Step, err == nil, p.Job(t, jobID).Runs[0].HasCheckpoint
	}
	const applied = "jidoka: applied retention "

	release := p.TakeLease(t)
	scrapes(t, p, "jidoka_leader 0\n")
	clock.Advance(10 * 24 * time.Hour)
	time.Sleep(150 * time.Millisecond)
	if events, step, patch, checkpoint := kept(failedJob, failedRun); events != 1 || step != "work" || !patch || !checkpoint || strings.Contains(p.Log.String(), applied) {
		t.Fatalf("a standby applied retention: %d events, step %q, patch %v, checkpoint %v", events, step, patch, checkpoint)
	}

	release()
	for deadline := time.Now().Add(soon); !strings.Contains(p.Log.String(), applied); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the leader applied no retention")
		}
	}
	if want := applied + "(compacted runs=0 events=1 patches=1 progress=1 checkpoints=1)"; !strings.Contains(p.Log.String(), want) {
		t.Fatalf("log = %s, want %q", p.Log, want)
	}
	if events, step, patch, checkpoint := kept(failedJob, failedRun); events != 0 || step != "" || patch || checkpoint {
		t.Fatalf("the failed run still has %d events, step %q, patch %v, checkpoint %v", events, step, patch, checkpoint)
	}
	if events, _, patch, checkpoint := kept(waitingJob, waitingRun); events != 1 || !patch || !checkpoint {
		t.Fatalf("the waiting run has %d events, patch %v, checkpoint %v, want all of them", events, patch, checkpoint)
	}
}

func TestRetentionPruneDeletesFactorySnapshotsNoRunNeeds(t *testing.T) {
	clock := planetest.NewClock(time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC))
	p := planetest.Start(t, planetest.Options{Clock: clock, Intervals: controlplane.Intervals{Retention: 10 * time.Millisecond}})
	for _, hash := range []string{"unused", "queued"} {
		job, _, err := p.Stores.Jobs.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "api", Repo: "owner/repo", Title: hash, Body: "Work", Agent: "default", CreatedBy: "alice", SourceKey: "api:snapshot-prune-" + hash})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Stores.Jobs.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, p.Stores.Factory.ForRun(hash, []byte(hash)), 0); err != nil {
			t.Fatal(err)
		}
		if hash == "unused" {
			if _, err := cancel(t, p, job.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := p.Stores.Factory.Snapshot(t.Context(), "unused"); err != nil {
		t.Fatalf("the snapshot of a job that was just cancelled = %v, want it kept", err)
	}

	clock.Advance(24 * time.Hour)
	for deadline := time.Now().Add(soon); ; time.Sleep(5 * time.Millisecond) {
		_, err := p.Stores.Factory.Snapshot(t.Context(), "unused")
		if errors.Is(err, factory.ErrNotFound) {
			break
		}
		if err != nil || time.Now().After(deadline) {
			t.Fatalf("unused snapshot = %v, want ErrNotFound", err)
		}
	}
	if _, err := p.Stores.Factory.Snapshot(t.Context(), "queued"); err != nil {
		t.Fatalf("snapshot of a queued run lost: %v", err)
	}
}

func TestReloadUpdatesRetentionSettingsLive(t *testing.T) {
	const applied, day = "jidoka: applied retention (compacted runs=", 24 * time.Hour
	files := newFactoryFiles(t)
	clock := planetest.NewClock(time.Now())
	p := files.start(t, planetest.Options{Clock: clock, Intervals: controlplane.Intervals{Retention: 10 * time.Millisecond}})
	job := p.StartJob(t, planetest.NewJob("failed"))
	runner := p.NewRunner(t, "runner-1")
	run := runner.Next(t).RunID
	sendEvents(t, runner, run, stepEvent(1, "work"), outputEvent(2, "stdout", "one\n"), outputEvent(3, "stdout", "two\n"))
	runner.Complete(t, run, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1", FailedStep: "work", Patch: []byte("the patch"), Checkpoint: &runnerv1.Checkpoint{FailedStep: "work", HeadSHA: "aaa", BaseRef: "main", Patch: []byte("the checkpoint")}})
	keeps := func(patch, checkpoint bool) {
		t.Helper()
		_, err := planetest.Call(t, p.Operator.Runs.GetRunPatch, &jidokav1.GetRunPatchRequest{RunId: run})
		if err != nil && planetest.CodeOf(err) != connect.CodeNotFound {
			t.Fatal(err)
		}
		if has := p.Job(t, job.Id).Runs[0].HasCheckpoint; (err == nil) != patch || has != checkpoint {
			t.Fatalf("patch = %v, checkpoint = %v, want %v and %v; log = %s", err == nil, has, patch, checkpoint, p.Log)
		}
	}
	expires := func(want string) {
		t.Helper()
		for deadline := time.Now().Add(soon); !strings.Contains(p.Log.String(), want); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("log = %s, want %q", p.Log, want)
			}
		}
	}

	clock.Advance(2*day + time.Hour)
	time.Sleep(50 * time.Millisecond)
	if strings.Contains(p.Log.String(), applied) {
		t.Fatalf("retention applied before the reload: %s", p.Log)
	}
	files.configure(t, "server:\n  listen: 127.0.0.1:0\n  factory: factory\n  default_pipeline: default\n  retention_days: 14\n  output_retention_days: 2\n  checkpoint_retention_days: 3\ngithub:\n  handle: "+planetest.Handle+"\n  repositories:\n    - "+planetest.Repository+"\n")
	reloaded := planetest.Must(t, p.Operator.Pipelines.Reload, &jidokav1.ReloadRequest{})
	if want := []string{"server.retention_days: 30 -> 14", "server.output_retention_days: 7 -> 2", "server.checkpoint_retention_days: 7 -> 3"}; !slices.Equal(reloaded.Changed, want) || len(reloaded.RestartNeeded) != 0 {
		t.Fatalf("reload = %v, want %q and no restart", reloaded, want)
	}
	expires(applied + "1 events=0 patches=0 progress=0 checkpoints=0)")
	keeps(true, true)
	clock.Advance(day)
	expires(applied + "0 events=0 patches=0 progress=0 checkpoints=1)")
	keeps(true, false)
	clock.Advance(11 * day)
	expires("patches=1")
	keeps(false, false)
}
