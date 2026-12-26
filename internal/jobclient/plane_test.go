package jobclient_test

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/jobclient"
	"github.com/LeonBerner/tsune/internal/jobclient/jobclienttest"
)

const watchedJob = "j_5be2d863b6ca1daf"

type (
	jobsStream = *connect.ServerStream[tsunev1.WatchJobsResponse]
	jobStream  = *connect.ServerStream[tsunev1.WatchJobResponse]
)

type plane struct {
	tsunev1connect.UnimplementedJobServiceHandler
	jobs func(ctx context.Context, connection int, stream jobsStream) error
	job  func(ctx context.Context, connection int, since *int64, stream jobStream) error

	dials func(ctx context.Context, try int) error

	mu     sync.Mutex
	dialed []time.Time
	opened int
	open   int
}

func (p *plane) enter() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.opened++
	p.open++
	return p.opened
}

func (p *plane) leave() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.open--
}

func (p *plane) tries() []time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.dialed)
}

func (p *plane) openNow() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open
}

func (p *plane) WatchJobs(ctx context.Context, _ *connect.Request[tsunev1.WatchJobsRequest], stream *connect.ServerStream[tsunev1.WatchJobsResponse]) error {
	connection := p.enter()
	defer p.leave()
	return p.jobs(ctx, connection, stream)
}

func (p *plane) WatchJob(ctx context.Context, request *connect.Request[tsunev1.WatchJobRequest], stream *connect.ServerStream[tsunev1.WatchJobResponse]) error {
	connection := p.enter()
	defer p.leave()
	if request.Msg.JobId != watchedJob {
		return connect.NewError(connect.CodeNotFound, errors.New("no such job"))
	}
	return p.job(ctx, connection, request.Msg.SinceSeq, stream)
}

func (p *plane) serve(t *testing.T) jobclient.Dial {
	t.Helper()
	_, handler := tsunev1connect.NewJobServiceHandler(p)
	client := &http.Client{Transport: jobclienttest.Serve(t, handler)}
	return func(ctx context.Context) (jobclient.Streams, error) {
		p.mu.Lock()
		p.dialed = append(p.dialed, time.Now())
		try := len(p.dialed)
		p.mu.Unlock()
		if p.dials != nil {
			if err := p.dials(ctx, try); err != nil {
				return nil, err
			}
		}
		return tsunev1connect.NewJobServiceClient(client, "http://tsune.example.test"), nil
	}
}

func breaks() error { panic(http.ErrAbortHandler) }

func untilTheClientLeaves(ctx context.Context) error {
	<-ctx.Done()
	return ctx.Err()
}

func named(stream jobsStream, jobs ...string) {
	for _, job := range jobs {
		_ = stream.Send(&tsunev1.WatchJobsResponse{JobId: job})
	}
}

func beats(ctx context.Context, stream jobsStream, every, length time.Duration) {
	for end := time.Now().Add(length); time.Now().Before(end); {
		select {
		case <-time.After(every):
			_ = stream.Send(&tsunev1.WatchJobsResponse{Heartbeat: true})
		case <-ctx.Done():
			return
		}
	}
}

func isGone(err error) bool { return connect.CodeOf(err) == connect.CodeNotFound }

func endsWhenGone(err error, _ bool) bool { return isGone(err) }

func onFakeClock(t *testing.T, limit time.Duration, test func(t *testing.T, ctx context.Context)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), limit)
		defer cancel()
		test(t, ctx)
	})
}

func next[Update any](t *testing.T, watch *jobclient.Watch[Update]) Update {
	t.Helper()
	update, err := watch.Next()
	if err != nil {
		t.Fatalf("the watch ended: %v", err)
	}
	return update
}

func until[Update any](t *testing.T, watch *jobclient.Watch[Update], enough func(Update) bool) (seen []Update) {
	t.Helper()
	for {
		update := next(t, watch)
		seen = append(seen, update)
		if enough(update) {
			return seen
		}
	}
}

func inBackground[Update any](watch *jobclient.Watch[Update]) <-chan error {
	ended := make(chan error, 1)
	go func() {
		for {
			if _, err := watch.Next(); err != nil {
				ended <- err
				return
			}
		}
	}()
	return ended
}

func requireNoGoroutineOfAWatch(t *testing.T) {
	t.Helper()
	synctest.Wait()
	stacks := make([]byte, 1<<20)
	stacks = stacks[:runtime.Stack(stacks, true)]
	if strings.Contains(string(stacks), "/internal/jobclient.") {
		t.Errorf("a goroutine of the watch still runs:\n%s", stacks)
	}
}

func has(state jobclient.State) func(jobclient.JobsUpdate) bool {
	return func(update jobclient.JobsUpdate) bool { return update.Connection.State == state }
}
