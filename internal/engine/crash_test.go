package engine_test

import (
	"context"
	"sync"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/engine/enginetest"
	"github.com/LeonBerner/jidoka/internal/factory/live"
	"github.com/LeonBerner/jidoka/internal/factory/live/livetest"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func TestACrashAfterPostingPostsTheMessageTwiceNeverThrice(t *testing.T) {
	e := newEngine(t)
	job := newIssueJob(t, e)
	now := time.Now().Add(time.Minute)
	storeOf(e).SetClock(func() time.Time { return now })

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

	deliver(t, e)
	if posts != 1 {
		t.Fatalf("posts = %d, want 1 while the claim of the dead worker holds", posts)
	}

	now = now.Add(claimHeld + time.Second)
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
	second := enginetest.New(t, engine.Options{Store: first.Store, Snapshots: first.Snapshots, Live: livetest.New(live.Settings{Factory: factoryOf(first), Forges: first.Live.Settings().Forges, RunTimeout: time.Hour, Handle: "jidoka-bot"})})
	job := newIssueJob(t, first)
	var mu sync.Mutex
	posts := 0
	fakeForge(first).CommentFunc = func(context.Context, forge.RepoRef, int, string) error {
		mu.Lock()
		defer mu.Unlock()
		posts++
		return nil
	}
	setForges(second, first.Live.Settings().Forges)
	var wg sync.WaitGroup
	for _, worker := range []*engine.Engine{first, second, first, second} {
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
	storeOf(e).SetClock(func() time.Time { return now })
	job := newPrivateJob(t, e, "Crash")
	run := assignRun(t, e)
	complete(t, e, run.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "exit 1"})

	// The pass is cut off after the server took the message, as when the process dies.
	crashed, die := context.WithCancel(t.Context())
	defer die()
	spy.setOnPost(die)
	deliverOn(t, e, crashed)
	spy.setOnPost(nil)
	if row := webhookRow(t, e, job.ID); row.DeliveredAt != nil || row.Attempts != 0 {
		t.Fatalf("row = %+v, want it still owed", row)
	}

	now = now.Add(claimHeld + time.Second)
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
