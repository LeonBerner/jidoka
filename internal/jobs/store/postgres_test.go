package jobstore

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func TestConcurrentClaimRunNoDuplicates(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()

	const totalRuns = 20
	wantIDs := map[string]bool{}
	for i := range totalRuns {
		ticket := createTicket(t, store, fmt.Sprintf("claim:%d", i))
		run, err := store.QueueRun(ctx, ticket.ID, "codex", nil)
		if err != nil {
			t.Fatalf("QueueRun %d: %v", i, err)
		}
		wantIDs[run.ID] = true
	}

	var mu sync.Mutex
	claimed := map[string]int{}
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for g := range 8 {
		wg.Add(1)
		go func(runner string) {
			defer wg.Done()
			for {
				claim, err := store.ClaimRun(ctx, runner, []string{"codex"}, time.Now().Add(time.Minute), nil)
				if err != nil {
					errCh <- err
					return
				}
				if claim == nil {
					return
				}
				mu.Lock()
				claimed[claim.Run.ID]++
				mu.Unlock()
			}
		}(fmt.Sprintf("runner-%d", g))
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("ClaimRun error: %v", err)
	}
	if len(claimed) != totalRuns {
		t.Fatalf("claimed %d unique runs, want %d", len(claimed), totalRuns)
	}
	for id, count := range claimed {
		if !wantIDs[id] || count != 1 {
			t.Fatalf("run %s claimed %d times (expected=%v)", id, count, wantIDs[id])
		}
	}
}

func TestConcurrentCreateTicketDeduplication(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()

	t.Run("same source key", func(t *testing.T) {
		var createdCount atomic.Int32
		var ids sync.Map
		var wg sync.WaitGroup
		errCh := make(chan error, 8)
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				tk, created, err := store.CreateTicket(ctx, request("concurrent:same-key"))
				if err != nil {
					errCh <- err
					return
				}
				if created {
					createdCount.Add(1)
				}
				ids.Store(tk.ID, true)
			}()
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("CreateTicket error: %v", err)
		}
		if createdCount.Load() != 1 {
			t.Fatalf("createdCount = %d, want 1", createdCount.Load())
		}
		uniqueIDs := 0
		ids.Range(func(_, _ any) bool { uniqueIDs++; return true })
		if uniqueIDs != 1 {
			t.Fatalf("unique ticket IDs = %d, want 1", uniqueIDs)
		}
	})

	t.Run("same schedule", func(t *testing.T) {
		var createdCount atomic.Int32
		var ids sync.Map
		var wg sync.WaitGroup
		errCh := make(chan error, 8)
		for i := range 8 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				req := request(fmt.Sprintf("sched:key:%d", idx))
				req.Source = "schedule:nightly"
				tk, created, err := store.CreateTicket(ctx, req)
				if err != nil {
					errCh <- err
					return
				}
				if created {
					createdCount.Add(1)
				}
				ids.Store(tk.ID, true)
			}(i)
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("CreateTicket schedule error: %v", err)
		}
		if createdCount.Load() != 1 {
			t.Fatalf("schedule createdCount = %d, want 1", createdCount.Load())
		}
		uniqueIDs := 0
		ids.Range(func(_, _ any) bool { uniqueIDs++; return true })
		if uniqueIDs != 1 {
			t.Fatalf("unique schedule ticket IDs = %d, want 1", uniqueIDs)
		}
	})
}

func TestConcurrentCompleteRunSingleTransition(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()

	ticket := createTicket(t, store, "complete:race")
	claim := claimRun(t, store, ticket)

	var succeeded atomic.Int32
	var notActive atomic.Int32
	var wg sync.WaitGroup
	errCh := make(chan error, 6)
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, transitioned, err := store.CompleteRun(ctx, runstore.Completion{
				RunID:  claim.Run.ID,
				Status: runs.Succeeded,
			}, jobs.RunEnded{Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Finished"}}, nil, nil)
			switch {
			case err == nil && transitioned:
				succeeded.Add(1)
			case errors.Is(err, runstore.ErrNotActive):
				notActive.Add(1)
			default:
				errCh <- fmt.Errorf("unexpected result: transitioned=%v err=%v", transitioned, err)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
	if succeeded.Load() != 1 || notActive.Load() != 5 {
		t.Fatalf("succeeded=%d notActive=%d, want 1 and 5", succeeded.Load(), notActive.Load())
	}
	entries, err := store.Entries(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	reports := 0
	for _, e := range entries {
		if e.Kind == EntryReport {
			reports++
		}
	}
	if reports != 1 {
		t.Fatalf("report entries = %d, want 1", reports)
	}
}

func TestConcurrentAddInputDuplicateSourceKey(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()

	ticket := createTicket(t, store, "concurrent:add-input:base")
	if _, _, err := store.Apply(ctx, ticket.ID, endedAsPR(jobs.PRReady, 12)); err != nil {
		t.Fatal(err)
	}

	var addedCount atomic.Int32
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, added, err := store.AddInput(ctx, ticket.ID, Input{
				Kind:      EntryComment,
				Author:    "bob",
				Body:      "same comment",
				SourceKey: "concurrent:add-input:dup",
			})
			if err != nil {
				errCh <- err
				return
			}
			if got.ID != ticket.ID {
				errCh <- fmt.Errorf("got ticket ID %q, want %q", got.ID, ticket.ID)
				return
			}
			if added {
				addedCount.Add(1)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("AddInput error: %v", err)
	}
	if addedCount.Load() != 1 {
		t.Fatalf("addedCount = %d, want 1", addedCount.Load())
	}
}

func TestConcurrentScheduleContentionInAddInputAndStewardRequeue(t *testing.T) {
	ctx := t.Context()

	t.Run("AddInput vs CreateTicket", func(t *testing.T) {
		store := openStore(t)
		for i := range 10 {
			schedule := fmt.Sprintf("schedule:race-input-%d", i)
			firstReq := request(fmt.Sprintf("race:input:first:%d", i))
			firstReq.Source = schedule
			first, created, err := store.CreateTicket(ctx, firstReq)
			if err != nil || !created {
				t.Fatalf("iter %d: create first: created=%v err=%v", i, created, err)
			}
			if _, _, err := store.Apply(ctx, first.ID, endedAsPR(jobs.PRReady, 100+i)); err != nil {
				t.Fatal(err)
			}

			freshKey := fmt.Sprintf("race:input:fresh:%d", i)
			var wg sync.WaitGroup
			var inputAdded bool
			var inputErr error
			var secondCreated bool
			var secondErr error

			wg.Add(2)
			go func() {
				defer wg.Done()
				_, inputAdded, inputErr = store.AddInput(ctx, first.ID, Input{
					Kind:      EntryComment,
					Author:    "alice",
					Body:      "Fix lint",
					SourceKey: freshKey,
				})
			}()
			go func() {
				defer wg.Done()
				secondReq := request(fmt.Sprintf("race:input:second:%d", i))
				secondReq.Source = schedule
				_, secondCreated, secondErr = store.CreateTicket(ctx, secondReq)
			}()
			wg.Wait()

			if secondErr != nil {
				t.Fatalf("iter %d: CreateTicket err = %v", i, secondErr)
			}
			switch {
			case inputErr == nil:
				if !inputAdded {
					t.Fatalf("iter %d: AddInput silently dropped fresh SourceKey (added=false, err=nil)", i)
				}
				if secondCreated {
					t.Fatalf("iter %d: both AddInput and CreateTicket transitioned to working", i)
				}
			case errors.Is(inputErr, jobs.ErrStillWorking):
				if inputAdded {
					t.Fatalf("iter %d: AddInput returned added=true with jobs.ErrStillWorking", i)
				}
				if !secondCreated {
					t.Fatalf("iter %d: AddInput got jobs.ErrStillWorking without second ticket created", i)
				}
				if _, err := store.TicketBySourceKey(ctx, freshKey); !errors.Is(err, ErrNotFound) {
					t.Fatalf("iter %d: fresh SourceKey recorded despite jobs.ErrStillWorking: err=%v", i, err)
				}
			default:
				t.Fatalf("iter %d: unexpected AddInput err = %v", i, inputErr)
			}
		}
	})

	t.Run("StewardRequeue vs CreateTicket", func(t *testing.T) {
		store := openStore(t)
		for i := range 10 {
			schedule := fmt.Sprintf("schedule:race-steward-%d", i)
			firstReq := request(fmt.Sprintf("race:steward:first:%d", i))
			firstReq.Source = schedule
			first, created, err := store.CreateTicket(ctx, firstReq)
			if err != nil || !created {
				t.Fatalf("iter %d: create first: created=%v err=%v", i, created, err)
			}
			if _, _, err := store.Apply(ctx, first.ID, runEnd{
				State:    jobs.PRReady,
				PRNumber: 200 + i,
				Shipping: `{"head":"sha1"}`,
			}.ended()); err != nil {
				t.Fatal(err)
			}
			listed, err := store.Ticket(ctx, first.ID)
			if err != nil {
				t.Fatal(err)
			}

			var wg sync.WaitGroup
			var requeued bool
			var stewardErr error
			var secondCreated bool
			var secondErr error

			wg.Add(2)
			go func() {
				defer wg.Done()
				_, requeued, stewardErr = store.StewardRequeue(ctx, listed, StewardRequeueRequest{
					MaxRetries: 2,
					Prompt:     "fix failing check",
				})
			}()
			go func() {
				defer wg.Done()
				secondReq := request(fmt.Sprintf("race:steward:second:%d", i))
				secondReq.Source = schedule
				_, secondCreated, secondErr = store.CreateTicket(ctx, secondReq)
			}()
			wg.Wait()

			if secondErr != nil {
				t.Fatalf("iter %d: CreateTicket err = %v", i, secondErr)
			}
			if stewardErr != nil {
				t.Fatalf("iter %d: StewardRequeue returned error %v, want nil", i, stewardErr)
			}
			if requeued && secondCreated {
				t.Fatalf("iter %d: both StewardRequeue and CreateTicket transitioned to working", i)
			}
			if !requeued && !secondCreated {
				t.Fatalf("iter %d: neither StewardRequeue nor CreateTicket succeeded", i)
			}
		}
	})
}
