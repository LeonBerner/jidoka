package controlplane_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/identity"
)

type (
	jobStream   = planetest.Stream[jidokav1.WatchJobResponse]
	boardStream = planetest.Stream[jidokav1.WatchJobsResponse]
)

func watchJob(t *testing.T, p *planetest.Plane, id string, since *int64) *jobStream {
	t.Helper()
	return planetest.Watch(t, p.Operator.Jobs.WatchJob, &jidokav1.WatchJobRequest{JobId: id, SinceSeq: since})
}

func opened(t *testing.T, stream *jobStream, at int64) {
	t.Helper()
	first := stream.Next(func(*jidokav1.WatchJobResponse) bool { return true })
	if first.Seq != at || first.Event != nil || first.RunId != "" {
		t.Fatalf("first message = %v, want one that has no event and no run and starts at %d", first, at)
	}
}

func lastSeq(t *testing.T, p *planetest.Plane, id string) int64 {
	t.Helper()
	return watchJob(t, p, id, nil).Next(func(*jidokav1.WatchJobResponse) bool { return true }).Seq
}

func nextEvents(t *testing.T, stream *jobStream, from, to int64) *jidokav1.JobEvent {
	t.Helper()
	var last *jidokav1.JobEvent
	for want := from; want <= to; want++ {
		message := stream.Next(func(message *jidokav1.WatchJobResponse) bool { return message.Event != nil })
		if message.Seq != want || message.Event.Seq != want {
			t.Fatalf("message = %v, want the event at %d", message, want)
		}
		last = message.Event
	}
	return last
}

func nextRunOf(t *testing.T, stream *jobStream) string {
	t.Helper()
	message := stream.Next(func(message *jidokav1.WatchJobResponse) bool { return message.RunId != "" })
	if message.Event != nil {
		t.Fatalf("message = %v, want one that names a run and has no event", message)
	}
	return message.RunId
}

func flip(t *testing.T, p *planetest.Plane, id string) {
	t.Helper()
	change := cancel
	if p.Job(t, id).Job.State == jidokav1.JobState_JOB_STATE_CANCELLED {
		change = rerun
	}
	if _, err := change(t, p, id); err != nil {
		t.Fatal(err)
	}
}

func TestWatchJobReplaysTheEventsAfterSinceSeqInOrderThenSendsEachNewOne(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	id := p.StartJob(t, planetest.NewJob("w1")).Id
	flip(t, p, id)
	flip(t, p, id)
	flip(t, p, id)
	last := lastSeq(t, p, id)
	if last < 4 {
		t.Fatalf("the job's log ends at %d, want an event for each change", last)
	}

	stream := watchJob(t, p, id, new(int64(1)))
	opened(t, stream, 1)
	nextEvents(t, stream, 2, last)

	flip(t, p, id)
	live := nextEvents(t, stream, last+1, last+1)
	if live.Type == "" || live.Actor != planetest.OperatorName || live.Version != 1 || live.At == nil || !json.Valid([]byte(live.Body)) {
		t.Fatalf("live event = %v", live)
	}
}

func TestWatchJobStartsFromTheWholeLogWhenSinceSeqIsZero(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	id := p.StartJob(t, planetest.NewJob("w0")).Id
	flip(t, p, id)
	stream := watchJob(t, p, id, new(int64(0)))
	opened(t, stream, 0)
	nextEvents(t, stream, 1, lastSeq(t, p, id))
}

func TestReconnectingWithTheLastSeqLeavesNoGapAndNoDuplicate(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	id := p.StartJob(t, planetest.NewJob("w-reconnect")).Id
	flip(t, p, id)
	read := lastSeq(t, p, id)
	stream := watchJob(t, p, id, new(int64(0)))
	opened(t, stream, 0)
	nextEvents(t, stream, 1, read)

	flip(t, p, id)
	flip(t, p, id)

	again := watchJob(t, p, id, &read)
	opened(t, again, read)
	last := lastSeq(t, p, id)
	nextEvents(t, again, read+1, last)
	flip(t, p, id)
	nextEvents(t, again, last+1, last+1)
}

func TestWatchJobWithoutSinceSeqStartsFromNow(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	id := p.StartJob(t, planetest.NewJob("w-now")).Id
	flip(t, p, id)
	last := lastSeq(t, p, id)
	if last < 2 {
		t.Fatalf("the job's log ends at %d, want a log with a past", last)
	}
	stream := watchJob(t, p, id, nil)
	opened(t, stream, last)
	flip(t, p, id)
	nextEvents(t, stream, last+1, last+1)
}

func TestWatchJobRefusesAnUnknownJobAndASinceSeqPastTheLog(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	id := p.StartJob(t, planetest.NewJob("w-past")).Id
	for name, test := range map[string]struct {
		id    string
		since *int64
		code  connect.Code
	}{
		"an unknown job":           {"j_missing", nil, connect.CodeNotFound},
		"a since_seq past the log": {id, new(int64(1000)), connect.CodeInvalidArgument},
		"a negative since_seq":     {id, new(int64(-1)), connect.CodeInvalidArgument},
	} {
		if unread, err := watchJob(t, p, test.id, test.since).End(); planetest.CodeOf(err) != test.code || len(unread) != 0 {
			t.Errorf("%s = %v after %v, want %s", name, err, unread, test.code)
		}
	}
}

func TestWatchJobNamesARunWhenItIsQueuedClaimedAndSendsOutput(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "runner-1")
	id := p.StartJob(t, planetest.NewJob("w-run")).Id
	flip(t, p, id)
	stream := watchJob(t, p, id, nil)
	flip(t, p, id)
	queued := nextRunOf(t, stream)

	run := runner.Next(t)
	if run.RunID != queued {
		t.Fatalf("the stream named run %s when it was queued, want %s", queued, run.RunID)
	}
	started := stream.Next(func(message *jidokav1.WatchJobResponse) bool {
		return message.Event.GetType() == string(eventsv1.RunStarted)
	})
	claimed := stream.Next(func(*jidokav1.WatchJobResponse) bool { return true })
	if claimed.RunId != run.RunID || claimed.Event != nil || claimed.Seq != started.Seq {
		t.Fatalf("after the claim = %v, want run %s at seq %d", claimed, run.RunID, started.Seq)
	}

	sendEvents(t, runner, run.RunID, outputEvent(1, "stdout", "hello"))
	if named := nextRunOf(t, stream); named != run.RunID {
		t.Fatalf("after output the stream named %s, want run %s", named, run.RunID)
	}
}

func TestWatchJobEndsWithNotFoundWhenTheJobIsDeleted(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	id := p.StartJob(t, planetest.NewJob("w-deleted")).Id
	flip(t, p, id)
	stream := watchJob(t, p, id, nil)
	opened(t, stream, lastSeq(t, p, id))
	planetest.Must(t, p.Operator.Jobs.DeleteJob, &jidokav1.DeleteJobRequest{JobId: id})
	if _, err := stream.End(); planetest.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("the stream ended with %v, want NOT_FOUND", err)
	}
}

func watchBoard(t *testing.T, p *planetest.Plane) *boardStream {
	t.Helper()
	stream := planetest.Watch(t, p.Operator.Jobs.WatchJobs, &jidokav1.WatchJobsRequest{})
	if first := stream.Next(func(*jidokav1.WatchJobsResponse) bool { return true }); first.JobId != "" {
		t.Fatalf("first message = %v, want none naming a job", first)
	}
	return stream
}

func untilNamed(stream *boardStream, id string) (others map[string]int) {
	others = map[string]int{}
	stream.Next(func(message *jidokav1.WatchJobsResponse) bool {
		others[message.JobId]++
		return message.JobId == id
	})
	delete(others, id)
	return others
}

func TestWatchJobsOpensEmptyThenNamesAJobOnCreateChangeAndDelete(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	stream := watchBoard(t, p)
	id := p.StartJob(t, planetest.NewJob("ws1")).Id
	if others := untilNamed(stream, id); len(others) != 0 {
		t.Fatalf("after create the stream named %v, want only %s", others, id)
	}
	flip(t, p, id)
	settle(t, p, stream, "settled-change")
	flip(t, p, id)
	untilNamed(stream, id)
	flip(t, p, id)
	settle(t, p, stream, "settled-delete")
	planetest.Must(t, p.Operator.Jobs.DeleteJob, &jidokav1.DeleteJobRequest{JobId: id})
	untilNamed(stream, id)
}

func settle(t *testing.T, p *planetest.Plane, stream *boardStream, key string) (others map[string]int) {
	t.Helper()
	marker := p.StartJob(t, planetest.NewJob(key)).Id
	others = untilNamed(stream, marker)
	if _, err := cancel(t, p, marker); err != nil {
		t.Fatal(err)
	}
	for id, times := range untilNamed(stream, marker) {
		others[id] += times
	}
	return others
}

func TestWatchJobsNamesARunsLifecycleButNotItsOutput(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "runner-1")
	id := p.StartJob(t, planetest.NewJob("ws-run")).Id
	p.Queued(t, id)
	stream := watchBoard(t, p)
	run := runner.Next(t)
	untilNamed(stream, id)
	settle(t, p, stream, "settled-claim")

	sendEvents(t, runner, run.RunID, outputEvent(1, "stdout", "hello"))
	if others := settle(t, p, stream, "settled-output"); others[id] != 0 {
		t.Fatalf("the output of a run was named %d times on the board's stream", others[id])
	}
	runner.Complete(t, run.RunID, planetest.Succeeded("Done."))
	untilNamed(stream, id)
}

func TestAStreamSendsAtMostOneBatchEvery250Milliseconds(t *testing.T) {
	const changes, interval, lag = 12, 250 * time.Millisecond, 200 * time.Millisecond
	p := planetest.Start(t, planetest.Options{})
	id, last := p.StartJob(t, planetest.NewJob("ws-batch")).Id, p.StartJob(t, planetest.NewJob("ws-last")).Id
	p.Queued(t, id, last)
	stream := watchBoard(t, p)
	settle(t, p, stream, "settled-batch")

	changed := make(chan error, 1)
	started := time.Now()
	go func() {
		stop := func(job string) error {
			_, err := p.Operator.Jobs.CancelJob(context.WithoutCancel(t.Context()), connect.NewRequest(&jidokav1.CancelJobRequest{JobId: job}))
			return err
		}
		var err error
		for i := 0; i < changes && err == nil; i++ {
			if i%2 == 0 {
				err = stop(id)
			} else {
				_, err = p.Operator.Jobs.RerunJob(context.WithoutCancel(t.Context()), connect.NewRequest(&jidokav1.RerunJobRequest{JobId: id}))
			}
		}
		changed <- errors.Join(err, stop(last))
	}()

	var batches int
	var first time.Time
	for ended := false; !ended || batches == 0; {
		named := stream.Next(func(message *jidokav1.WatchJobsResponse) bool { return message.JobId == id || message.JobId == last })
		if named.JobId == last {
			ended = true
			continue
		}
		at := time.Now()
		if batches++; batches == 1 {
			first = at
		}
		if least := time.Duration(batches-1)*interval - lag; at.Sub(first) < least {
			t.Fatalf("%d batches came within %v, want at least %v", batches, at.Sub(first), least)
		}
	}
	if err := <-changed; err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took < changes*interval/2 && batches >= changes {
		t.Fatalf("%d changes in %v came as %d batches, want fewer", changes, took, batches)
	}
}

func TestAStreamSendsEachMessageAtOnceWhileItStaysOpen(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	started := time.Now()
	stream := planetest.Watch(t, p.Operator.Jobs.WatchJobs, &jidokav1.WatchJobsRequest{})
	first := stream.Next(func(*jidokav1.WatchJobsResponse) bool { return true })
	if elapsed := time.Since(started); first.JobId != "" || first.Heartbeat || elapsed > time.Second {
		t.Fatalf("the first message = %v after %v, want an empty one at once", first, elapsed)
	}
	id := p.StartJob(t, planetest.NewJob("ws-at-once")).Id
	created := time.Now()
	named := stream.Next(func(*jidokav1.WatchJobsResponse) bool { return true })
	if elapsed := time.Since(created); named.JobId != id || elapsed > time.Second {
		t.Fatalf("the next message = %v after %v, want one that names job %s at once", named, elapsed, id)
	}
}

func TestStreamsEndWhenTheServerShutsDown(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	stream := watchBoard(t, p)
	started := time.Now()
	if err := p.Stop(); err != nil {
		t.Fatalf("Serve = %v", err)
	}
	if _, err := stream.End(); planetest.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("the stream ended with %v, want UNAVAILABLE", err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("shutting down took %v", elapsed)
	}
}

func TestAWatchEndsOnceItsTokenIsRevoked(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	id := p.StartJob(t, planetest.NewJob("watched")).Id
	flip(t, p, id)
	one := planetest.Watch(t, p.HostToken(t, "job-watcher", identity.ScopeRead).Jobs.WatchJob, &jidokav1.WatchJobRequest{JobId: id})
	all := planetest.Watch(t, p.HostToken(t, "board-watcher", identity.ScopeRead).Jobs.WatchJobs, &jidokav1.WatchJobsRequest{})
	one.Next(func(*jidokav1.WatchJobResponse) bool { return true })
	all.Next(func(*jidokav1.WatchJobsResponse) bool { return true })

	for _, name := range []string{"job-watcher", "board-watcher"} {
		planetest.Must(t, p.Operator.Tokens.RevokeToken, &jidokav1.RevokeTokenRequest{Name: name})
	}
	flip(t, p, id)
	_, oneErr := one.End()
	_, allErr := all.End()
	for name, err := range map[string]error{"WatchJob": oneErr, "WatchJobs": allErr} {
		if connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("%s after its token was revoked: %v", name, err)
		}
	}
}
