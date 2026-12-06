package engine

import (
	"context"
	"sync"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// A worker that dies after it sent a message and before it recorded the delivery leaves
// the row claimed. These tests end the pass's context from inside the send: the target
// took the message, and the record that would follow fails, as when the process is gone.

func TestACrashAfterPostingPostsTheMessageTwiceNeverThrice(t *testing.T) {
	e := newEngine(t)
	job := newIssueJob(t, e)
	now := time.Now().Add(time.Minute)
	e.now = func() time.Time { return now }

	crashed, die := context.WithCancel(t.Context())
	defer die()
	posts := 0
	fakeForge(e).CommentFunc = func(context.Context, forge.RepoRef, int, string) error {
		posts++
		if posts == 1 {
			die()
		}
		return nil
	}
	if err := e.Deliver(crashed); err == nil {
		t.Fatal("the pass that died recorded its delivery")
	}
	if row := messageRows(t, e, job.ID)[0]; row.DeliveredAt != nil || row.Attempts != 0 {
		t.Fatalf("row = %+v, want it still owed", row)
	}

	// A worker that starts at once finds the row held by the one that died.
	deliver(t, e)
	if posts != 1 {
		t.Fatalf("posts = %d, want 1 while the claim of the dead worker holds", posts)
	}

	// Once the claim runs out, a fresh worker posts it again, and then it is done.
	now = now.Add(deliveryHold + time.Second)
	deliver(t, e)
	now = now.Add(time.Hour)
	deliver(t, e)
	if posts != 2 {
		t.Fatalf("posts = %d, want exactly 2", posts)
	}
	if row := messageRows(t, e, job.ID)[0]; row.DeliveredAt == nil {
		t.Fatalf("row = %+v", row)
	}
}

func TestTwoWorkersPostAMessageOnce(t *testing.T) {
	first := newEngine(t)
	second := New(Options{Store: first.Store, Runs: first.Runs, Snapshots: first.Snapshots, Factory: first.Factory, Forges: first.Forges, RunTimeout: time.Hour, Handle: "jidoka-bot"})
	job := newIssueJob(t, first)
	var mu sync.Mutex
	posts := 0
	fakeForge(first).CommentFunc = func(context.Context, forge.RepoRef, int, string) error {
		mu.Lock()
		defer mu.Unlock()
		posts++
		return nil
	}
	second.Forges = first.Forges
	var wg sync.WaitGroup
	for _, worker := range []*Engine{first, second, first, second} {
		wg.Go(func() {
			if err := worker.Deliver(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if posts != 1 {
		t.Fatalf("posts = %d, want 1", posts)
	}
	if row := messageRows(t, first, job.ID)[0]; row.DeliveredAt == nil {
		t.Fatalf("row = %+v", row)
	}
}

func TestACrashAfterPostingTheWebhookPostsItTwiceWithOneKey(t *testing.T) {
	spy := newWebhookSpy(t, 200)
	e := newEngine(t)
	e.NotifyWebhook = spy.server.URL
	now := time.Now().Add(time.Minute)
	e.now = func() time.Time { return now }
	job := newPrivateJob(t, e, "Crash")
	run := assignRun(t, e)
	if err := e.Complete(t.Context(), run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"}); err != nil {
		t.Fatal(err)
	}

	// The pass is cut off after the server took the message, as when the process dies.
	crashed, die := context.WithCancel(t.Context())
	defer die()
	spy.setOnPost(die)
	deliverOn(t, e, crashed)
	spy.setOnPost(nil)
	if row := webhookRow(t, e, job.ID); row.DeliveredAt != nil || row.Attempts != 0 {
		t.Fatalf("row = %+v, want it still owed", row)
	}

	now = now.Add(deliveryHold + time.Second)
	deliver(t, e)
	now = now.Add(time.Hour)
	deliver(t, e)
	posts := spy.snapshot()
	if len(posts) != 2 || posts[0].Key == "" || posts[0].Key != posts[1].Key {
		t.Fatalf("posts = %+v, want two with one Idempotency-Key", posts)
	}
	if row := webhookRow(t, e, job.ID); row.DeliveredAt == nil || row.Key != posts[0].Key {
		t.Fatalf("row = %+v", row)
	}
}
