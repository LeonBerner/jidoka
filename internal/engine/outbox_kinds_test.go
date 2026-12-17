package engine

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/traces"
)

type stuckCollector struct {
	entered chan struct{}
	once    sync.Once
}

func (c *stuckCollector) Export(ctx context.Context, _ []traces.Span) error {
	c.once.Do(func() { close(c.entered) })
	<-ctx.Done()
	return ctx.Err()
}

func TestAStuckCollectorDoesNotDelayAMessage(t *testing.T) {
	e := newEngine(t)
	e.Store.SetTracing(true)
	collector := &stuckCollector{entered: make(chan struct{})}
	e.Traces = collector
	posted := make(chan int, 1)
	fakeForge(e).CommentFunc = func(_ context.Context, _ forge.RepoRef, number int, _ string) error {
		posted <- number
		return nil
	}

	traced := newJob(t, e, jobstore.NewJob{})
	if _, err := e.Store.Cancel(t.Context(), traced.ID, "ana"); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { e.runDeliveries(ctx); close(done) }()
	defer func() { stop(); <-done }()
	select {
	case <-collector.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the trace row was never sent")
	}

	newIssueJob(t, e)
	select {
	case number := <-posted:
		if number != 3 {
			t.Fatalf("posted to issue %d", number)
		}
	case <-time.After(3 * tickInterval):
		t.Fatal("a message waited for a collector that does not answer")
	}
}

type failingCollector struct{ calls atomic.Int32 }

func (c *failingCollector) Export(context.Context, []traces.Span) error {
	c.calls.Add(1)
	return errors.New("collector is down")
}

func TestAKindStopsClaimingAfterATransientFailure(t *testing.T) {
	e := newEngine(t)
	e.Store.SetTracing(true)
	collector := &failingCollector{}
	e.Traces = collector
	for n := range deliveryPage + 10 {
		job := newJob(t, e, jobstore.NewJob{Source: fmt.Sprintf("api-%d", n)})
		if _, err := e.Store.Cancel(t.Context(), job.ID, "ana"); err != nil {
			t.Fatal(err)
		}
	}

	deliver(t, e)
	if calls := int(collector.calls.Load()); calls != deliveryPage {
		t.Fatalf("the collector was asked %d times, want one page of %d", calls, deliveryPage)
	}
}
