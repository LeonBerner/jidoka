package jobstore

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
)

var decisions = map[string]func(ctx context.Context, store *Store, job, readRun string) (record.Job, error){
	"approval": func(ctx context.Context, store *Store, job, readRun string) (record.Job, error) {
		return store.ApproveGate(ctx, job, jobs.GateApproved{By: "bob", NextStep: "deploy", ReadRun: readRun})
	},
	"denial": func(ctx context.Context, store *Store, job, readRun string) (record.Job, error) {
		return store.DenyGate(ctx, job, jobs.GateDenied{By: "bob", ReadRun: readRun})
	},
}

func passToTheNextGate(t *testing.T, store *Store, job record.Job) record.Run {
	t.Helper()
	approved, err := store.ApproveGate(t.Context(), job.ID, jobs.GateApproved{By: "alice", NextStep: "implement"})
	if err != nil {
		t.Fatal(err)
	}
	_, run := pauseAtGate(t, store, approved, jobs.Gate{Step: "approve-prod"}, nil, true)
	return run
}

func stillWaitsAt(t *testing.T, store *Store, job record.Job, run string) {
	t.Helper()
	got := reload(t, store, job.ID)
	if got.State != jobs.Waiting || got.Gate == nil || got.Gate.Step != "approve-prod" || got.Gate.Run != run {
		t.Errorf("job = %s with gate %+v, want it still at the gate approve-prod of run %s", got.State, got.Gate, run)
	}
}

func TestAWaitingJobKeepsTheRunOfItsGateUntilADecision(t *testing.T) {
	for name, decide := range decisions {
		t.Run(name, func(t *testing.T) {
			store := openStore(t)
			paused, run := pauseAtGate(t, store, createJob(t, store, "api:gate"), jobs.Gate{Step: "approve"}, nil, true)
			for from, job := range map[string]record.Job{"the end of the run": paused, "a new read": reload(t, store, paused.ID)} {
				if job.Gate == nil || job.Gate.Run != run.ID {
					t.Errorf("%s gives gate %+v, want it to name run %s", from, job.Gate, run.ID)
				}
			}
			if _, err := decide(t.Context(), store, paused.ID, run.ID); err != nil {
				t.Fatalf("a decision that names the gate's run = %v", err)
			}
			if got := reload(t, store, paused.ID); got.State == jobs.Waiting || got.Gate == nil || got.Gate.Run != "" {
				t.Errorf("job = %s with gate %+v, want it decided and the gate with no run", got.State, got.Gate)
			}
		})
	}
}

func TestTheStoreRefusesADecisionOnAnEarlierGate(t *testing.T) {
	for name, decide := range decisions {
		t.Run(name, func(t *testing.T) {
			store := openStore(t)
			job, first := pauseAtGate(t, store, createJob(t, store, "api:two-gates"), jobs.Gate{Step: "approve-spec"}, nil, true)
			second := passToTheNextGate(t, store, job)
			_, other := pauseAtGate(t, store, createJob(t, store, "api:other"), jobs.Gate{Step: "approve-spec"}, nil, true)
			before, err := store.Entries(t.Context(), job.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, read := range []string{first.ID, other.ID, "no-such-run", " ", "\x00"} {
				if _, err := decide(t.Context(), store, job.ID, read); !errors.Is(err, jobs.ErrStale) {
					t.Errorf("read run %q: err = %v, want %v", read, err, jobs.ErrStale)
				}
			}
			stillWaitsAt(t, store, job, second.ID)
			if after, err := store.Entries(t.Context(), job.ID); err != nil || len(after) != len(before) {
				t.Errorf("the log went from %d to %d entries, err = %v, want no new entry", len(before), len(after), err)
			}
		})
	}
}

func TestADecisionIsRefusedWhenTheJobReachesItsNextGateJustBeforeIt(t *testing.T) {
	for name, decide := range decisions {
		t.Run(name, func(t *testing.T) {
			store := openStore(t)
			job, first := pauseAtGate(t, store, createJob(t, store, "api:in-between"), jobs.Gate{Step: "approve-spec"}, nil, true)
			var second record.Run
			// The store reads its clock before it opens the transaction of the decision.
			store.SetClock(func() time.Time {
				store.SetClock(time.Now)
				second = passToTheNextGate(t, store, job)
				return time.Now()
			})
			if _, err := decide(t.Context(), store, job.ID, first.ID); !errors.Is(err, jobs.ErrStale) {
				t.Errorf("err = %v, want %v", err, jobs.ErrStale)
			}
			stillWaitsAt(t, store, job, second.ID)
		})
	}
}

func TestADenialThatNamesNoRunNeedsNoCheckpoint(t *testing.T) {
	store := openStore(t)
	job, _ := pauseAtGate(t, store, createJob(t, store, "api:no-checkpoint"), jobs.Gate{Step: "approve"}, nil, false)
	if denied, err := decisions["denial"](t.Context(), store, job.ID, ""); err != nil || denied.State != jobs.Cancelled {
		t.Fatalf("denial = %s, %v, want the job cancelled", denied.State, err)
	}
}

func TestOnlyOneOfTheDecisionsAtTheSameMomentCounts(t *testing.T) {
	store := openStore(t)
	const people = 8
	job, run := pauseAtGate(t, store, createJob(t, store, "api:at-once"), jobs.Gate{Step: "approve"}, nil, true)
	errs := make([]error, people)
	start := make(chan struct{})
	var asked sync.WaitGroup
	for i := range people {
		decide := decisions["approval"]
		if i%2 == 1 {
			decide = decisions["denial"]
		}
		asked.Go(func() {
			<-start
			_, errs[i] = decide(t.Context(), store, job.ID, run.ID)
		})
	}
	close(start)
	asked.Wait()
	counted := 0
	for _, err := range errs {
		switch {
		case err == nil:
			counted++
		case !errors.Is(err, jobs.ErrNotWaiting):
			t.Errorf("err = %v, want %v", err, jobs.ErrNotWaiting)
		}
	}
	if counted != 1 {
		t.Errorf("%d decisions counted, want 1", counted)
	}
}
