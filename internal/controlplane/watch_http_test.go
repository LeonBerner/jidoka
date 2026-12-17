package controlplane

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

const (
	// arrives is how long a message the server must send may take.
	arrives = 3 * time.Second
	// silence is how long a test waits to be sure a stream sends nothing.
	silence = 700 * time.Millisecond
)

// messages reads a server stream in the background, so a test can wait for the
// next message, or for none.
type messages[T any] struct {
	t       *testing.T
	results chan result[T]
	cancel  context.CancelFunc
}

type result[T any] struct {
	message *T
	err     error
	at      time.Time
}

// readStream opens a stream with open and reads it until it ends or the test does.
func readStream[T any](t *testing.T, open func(context.Context) (*connect.ServerStreamForClient[T], error)) *messages[T] {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	stream, err := open(ctx)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	m := &messages[T]{t: t, results: make(chan result[T], 256), cancel: cancel}
	go func() {
		defer stream.Close()
		for stream.Receive() {
			m.results <- result[T]{message: stream.Msg(), at: time.Now()}
		}
		err := stream.Err()
		if err == nil {
			err = io.EOF
		}
		m.results <- result[T]{err: err, at: time.Now()}
	}()
	t.Cleanup(cancel)
	return m
}

// next is the next message, which must arrive within arrives.
func (m *messages[T]) next() result[T] {
	m.t.Helper()
	select {
	case r := <-m.results:
		if r.err != nil {
			m.t.Fatalf("the stream ended: %v", r.err)
		}
		return r
	case <-time.After(arrives):
		m.t.Fatal("no message arrived")
		return result[T]{}
	}
}

// ends is the error that ends the stream, which must come within arrives.
func (m *messages[T]) ends() error {
	m.t.Helper()
	select {
	case r := <-m.results:
		if r.err == nil {
			m.t.Fatalf("a message arrived instead: %v", r.message)
		}
		return r.err
	case <-time.After(arrives):
		m.t.Fatal("the stream did not end")
		return nil
	}
}

// maybe is the next message if one arrives within silence.
func (m *messages[T]) maybe() (result[T], bool) {
	m.t.Helper()
	select {
	case r := <-m.results:
		if r.err != nil {
			m.t.Fatalf("the stream ended: %v", r.err)
		}
		return r, true
	case <-time.After(silence):
		return result[T]{}, false
	}
}

// none checks that nothing arrives for a while.
func (m *messages[T]) none() {
	m.t.Helper()
	select {
	case r := <-m.results:
		m.t.Fatalf("an unexpected message or end: %v, %v", r.message, r.err)
	case <-time.After(silence):
	}
}

func (f *fixture) streamClient() jidokav1connect.JobServiceClient {
	return jidokav1connect.NewJobServiceClient(f.http.Client(), f.http.URL+"/api")
}

func (f *fixture) watchJob(t *testing.T, request *jidokav1.WatchJobRequest) *messages[jidokav1.WatchJobResponse] {
	t.Helper()
	return readStream(t, func(ctx context.Context) (*connect.ServerStreamForClient[jidokav1.WatchJobResponse], error) {
		return f.streamClient().WatchJob(ctx, withToken(connect.NewRequest(request), f.token))
	})
}

func (f *fixture) watchJobs(t *testing.T) *messages[jidokav1.WatchJobsResponse] {
	t.Helper()
	return readStream(t, func(ctx context.Context) (*connect.ServerStreamForClient[jidokav1.WatchJobsResponse], error) {
		return f.streamClient().WatchJobs(ctx, withToken(connect.NewRequest(&jidokav1.WatchJobsRequest{}), f.token))
	})
}

// newJob stores a working job.
func (f *fixture) newJob(t *testing.T, key string) jobstore.Job {
	t.Helper()
	job, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "api", Repo: "owner/repo", Title: "T", Body: "Do it", Agent: "default", CreatedBy: "alice", SourceKey: key})
	if err != nil {
		t.Fatal(err)
	}
	return job
}

// flip writes one event to a job's log: it cancels a working job, or runs a
// cancelled one again.
func (f *fixture) flip(t *testing.T, job jobstore.Job) {
	t.Helper()
	current, err := f.store.Job(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.State == "working" {
		_, err = f.store.Cancel(t.Context(), job.ID, "alice")
	} else {
		_, err = f.store.Rerun(t.Context(), job.ID, "alice", "")
	}
	if err != nil {
		t.Fatal(err)
	}
}

// flipTo writes events until a job's log ends at seq.
func (f *fixture) flipTo(t *testing.T, job jobstore.Job, seq int64) {
	t.Helper()
	for {
		last, err := f.store.LastEventSeq(t.Context(), job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if last >= seq {
			return
		}
		f.flip(t, job)
	}
}

func seqs(t *testing.T, stream *messages[jidokav1.WatchJobResponse], count int) []int64 {
	t.Helper()
	got := make([]int64, count)
	for i := range got {
		message := stream.next().message
		if message.Event == nil || message.Event.Seq != message.Seq {
			t.Fatalf("message %d = %v, want an event with the stream's seq", i, message)
		}
		got[i] = message.Seq
	}
	return got
}

func equalSeqs(got []int64, want ...int64) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestWatchJobReplaysTheEventsAfterSinceSeqInOrderThenSendsEachNewOne(t *testing.T) {
	f := newFixture(t)
	job := f.newJob(t, "w1")
	f.flipTo(t, job, 4)

	stream := f.watchJob(t, &jidokav1.WatchJobRequest{JobId: job.ID, SinceSeq: new(int64(1))})
	if first := stream.next().message; first.Seq != 1 || first.Event != nil || first.RunId != "" {
		t.Fatalf("first message = %v, want one that has no event and no run and starts at 1", first)
	}
	if got := seqs(t, stream, 3); !equalSeqs(got, 2, 3, 4) {
		t.Fatalf("replayed seqs = %v, want [2 3 4]", got)
	}

	f.flip(t, job)
	live := stream.next().message
	if live.Seq != 5 || live.Event.Type == "" || live.Event.Actor != "alice" || live.Event.Version != 1 || live.Event.At == nil || !json.Valid([]byte(live.Event.Body)) {
		t.Fatalf("live message = %v", live)
	}
	stream.none()
}

func TestWatchJobStartsFromTheWholeLogWhenSinceSeqIsZero(t *testing.T) {
	f := newFixture(t)
	job := f.newJob(t, "w0")
	f.flipTo(t, job, 2)
	stream := f.watchJob(t, &jidokav1.WatchJobRequest{JobId: job.ID, SinceSeq: new(int64(0))})
	if first := stream.next().message; first.Seq != 0 {
		t.Fatalf("first message = %v", first)
	}
	if got := seqs(t, stream, 2); !equalSeqs(got, 1, 2) {
		t.Fatalf("seqs = %v, want [1 2]", got)
	}
}

func TestReconnectingWithTheLastSeqLeavesNoGapAndNoDuplicate(t *testing.T) {
	f := newFixture(t)
	job := f.newJob(t, "w-reconnect")
	f.flipTo(t, job, 3)

	stream := f.watchJob(t, &jidokav1.WatchJobRequest{JobId: job.ID, SinceSeq: new(int64(0))})
	stream.next()
	if got := seqs(t, stream, 3); !equalSeqs(got, 1, 2, 3) {
		t.Fatalf("seqs = %v", got)
	}
	stream.cancel()

	// Events written while no stream is open.
	f.flipTo(t, job, 6)

	again := f.watchJob(t, &jidokav1.WatchJobRequest{JobId: job.ID, SinceSeq: new(int64(3))})
	if first := again.next().message; first.Seq != 3 {
		t.Fatalf("first message = %v, want one that starts at 3", first)
	}
	if got := seqs(t, again, 3); !equalSeqs(got, 4, 5, 6) {
		t.Fatalf("seqs after reconnecting = %v, want [4 5 6]", got)
	}
	again.none()
}

func TestWatchJobWithoutSinceSeqStartsFromNow(t *testing.T) {
	f := newFixture(t)
	job := f.newJob(t, "w-now")
	f.flipTo(t, job, 3)

	stream := f.watchJob(t, &jidokav1.WatchJobRequest{JobId: job.ID})
	if first := stream.next().message; first.Seq != 3 || first.Event != nil {
		t.Fatalf("first message = %v, want one that starts at 3", first)
	}
	stream.none()

	f.flip(t, job)
	if got := seqs(t, stream, 1); !equalSeqs(got, 4) {
		t.Fatalf("seqs = %v, want [4]", got)
	}
}

func TestWatchJobRefusesAnUnknownJobAndASinceSeqPastTheLog(t *testing.T) {
	f := newFixture(t)
	if err := f.watchJob(t, &jidokav1.WatchJobRequest{JobId: "j_missing"}).ends(); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("an unknown job = %v, want NOT_FOUND", err)
	}
	job := f.newJob(t, "w-past")
	if err := f.watchJob(t, &jidokav1.WatchJobRequest{JobId: job.ID, SinceSeq: new(int64(2))}).ends(); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a since_seq past the log = %v, want INVALID_ARGUMENT", err)
	}
	if err := f.watchJob(t, &jidokav1.WatchJobRequest{JobId: job.ID, SinceSeq: new(int64(-1))}).ends(); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a negative since_seq = %v, want INVALID_ARGUMENT", err)
	}
}

func TestWatchJobNamesARunWhenItIsQueuedClaimedAndSendsOutput(t *testing.T) {
	f := newFixture(t)
	job := f.newJob(t, "w-run")
	stream := f.watchJob(t, &jidokav1.WatchJobRequest{JobId: job.ID})
	stream.next()

	queued, err := f.store.QueueRun(t.Context(), job.ID, "claude", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := stream.next().message; got.RunId != queued.ID || got.Event != nil || got.Seq != 1 {
		t.Fatalf("after queueing = %v, want run %s and seq 1", got, queued.ID)
	}

	if claim, err := f.store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, time.Now().Add(time.Minute), nil, nil); err != nil || claim == nil {
		t.Fatalf("claim = %v, err = %v", claim, err)
	}
	// A claim logs the run's start, then names the run.
	if got := stream.next().message; got.Event.GetType() != string(eventsv1.RunStarted) || got.Seq != 2 {
		t.Fatalf("after claiming = %v, want the run.started event at seq 2", got)
	}
	if got := stream.next().message; got.RunId != queued.ID || got.Event != nil || got.Seq != 2 {
		t.Fatalf("after claiming = %v, want run %s at seq 2", got, queued.ID)
	}

	event := json.RawMessage(`{"sequence":1,"time":"2026-01-02T03:04:05Z","type":"process.output","message":"hello"}`)
	if _, err := f.runs.IngestEvents(t.Context(), queued.ID, []json.RawMessage{event}); err != nil {
		t.Fatal(err)
	}
	if got := stream.next().message; got.RunId != queued.ID {
		t.Fatalf("after output = %v, want run %s", got, queued.ID)
	}
	stream.none()
}

func TestWatchJobEndsWithNotFoundWhenTheJobIsDeleted(t *testing.T) {
	f := newFixture(t)
	job := f.newJob(t, "w-deleted")
	f.flip(t, job) // cancelled, so it can be deleted
	stream := f.watchJob(t, &jidokav1.WatchJobRequest{JobId: job.ID})
	stream.next()

	if err := f.store.DeleteJob(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	if err := stream.ends(); codeOf(err) != connect.CodeNotFound {
		t.Fatalf("the stream ended with %v, want NOT_FOUND", err)
	}
}

func TestWatchJobsOpensEmptyThenNamesAJobOnCreateChangeAndDelete(t *testing.T) {
	f := newFixture(t)
	stream := f.watchJobs(t)
	if first := stream.next().message; first.JobId != "" {
		t.Fatalf("first message = %v, want none naming a job", first)
	}
	stream.none()

	job := f.newJob(t, "ws1")
	if got := stream.next().message; got.JobId != job.ID {
		t.Fatalf("after create = %v, want %s", got, job.ID)
	}
	f.flip(t, job)
	if got := stream.next().message; got.JobId != job.ID {
		t.Fatalf("after change = %v, want %s", got, job.ID)
	}
	if err := f.store.DeleteJob(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	if got := stream.next().message; got.JobId != job.ID {
		t.Fatalf("after delete = %v, want %s", got, job.ID)
	}
	stream.none()
}

func TestWatchJobsNamesARunsLifecycleButNotItsOutput(t *testing.T) {
	f := newFixture(t)
	job := f.newJob(t, "ws-run")
	stream := f.watchJobs(t)
	stream.next()

	queued, err := f.store.QueueRun(t.Context(), job.ID, "claude", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := stream.next().message; got.JobId != job.ID {
		t.Fatalf("after queueing = %v", got)
	}
	if claim, err := f.store.ClaimRun(t.Context(), "runner-1", []string{"claude"}, time.Now().Add(time.Minute), nil, nil); err != nil || claim == nil {
		t.Fatalf("claim = %v, err = %v", claim, err)
	}
	if got := stream.next().message; got.JobId != job.ID {
		t.Fatalf("after claiming = %v", got)
	}

	event := json.RawMessage(`{"sequence":1,"time":"2026-01-02T03:04:05Z","type":"process.output","message":"hello"}`)
	if _, err := f.runs.IngestEvents(t.Context(), queued.ID, []json.RawMessage{event}); err != nil {
		t.Fatal(err)
	}
	stream.none()
}

func TestAStreamSendsAtMostOneBatchEvery250Milliseconds(t *testing.T) {
	f := newFixture(t)
	job := f.newJob(t, "ws-batch")
	stream := f.watchJobs(t)
	stream.next()

	f.flip(t, job)
	first := stream.next()
	// More changes to the job, straight after the first batch went out.
	f.flip(t, job)
	f.flip(t, job)
	f.flip(t, job)
	flipped := time.Since(first.at)
	batches := []result[jidokav1.WatchJobsResponse]{first, stream.next()}
	for {
		next, ok := stream.maybe()
		if !ok {
			break
		}
		batches = append(batches, next)
	}
	for i := 1; i < len(batches); i++ {
		if gap := batches[i].at.Sub(batches[i-1].at); gap < 200*time.Millisecond {
			t.Fatalf("batches %d and %d came %v apart, want at least 250ms (less the client's lag)", i-1, i, gap)
		}
		if batches[i].message.JobId != job.ID {
			t.Fatalf("batch %d = %v", i, batches[i].message)
		}
	}
	// Changes made well inside one interval are one batch, and so one message. A
	// slow machine can take longer than that to make them.
	if flipped < watchBatchInterval/2 && len(batches) != 2 {
		t.Fatalf("three changes made within %v came as %d batches, want 1", flipped, len(batches)-1)
	}
}

func TestAStreamSendsEachMessageAtOnceWhileItStaysOpen(t *testing.T) {
	// Each message reaches the client while the stream is still open, so nothing
	// in the handler chain holds a response back until the call ends.
	f := newFixture(t)
	stream := f.watchJobs(t)
	started := time.Now()
	stream.next()
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("the first message took %v", elapsed)
	}
	select {
	case r := <-stream.results:
		t.Fatalf("the stream ended or sent more: %v, %v", r.message, r.err)
	default:
	}
}

func TestAQuietStreamOutlivesTheServersTimeoutsAndItsLastMessage(t *testing.T) {
	stores := openTestStores(t)
	fakegh.Install(t, testConfig().GitHub.Handle)
	server, err := New(testConfig(), stores, testFactory(), "v", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	server.sendTimeout = 300 * time.Millisecond
	token, err := stores.Identity.CreateToken(t.Context(), "runner-1", identity.RoleAll)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewUnstartedServer(server.Handler())
	web.Config.Protocols = serverProtocols()
	web.Config.ReadTimeout, web.Config.WriteTimeout = 300*time.Millisecond, 300*time.Millisecond
	web.Start()
	t.Cleanup(web.Close)

	for name, httpClient := range map[string]*http.Client{"HTTP/1.1": web.Client(), "HTTP/2": h2c} {
		t.Run(name, func(t *testing.T) {
			client := jidokav1connect.NewJobServiceClient(httpClient, web.URL+"/api")
			stream := readStream(t, func(ctx context.Context) (*connect.ServerStreamForClient[jidokav1.WatchJobsResponse], error) {
				return client.WatchJobs(ctx, withToken(connect.NewRequest(&jidokav1.WatchJobsRequest{}), token))
			})
			stream.next()
			time.Sleep(time.Second) // well past the timeouts and the first message's deadline
			job, _, err := stores.Jobs.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "api", Repo: "owner/repo", Title: "T", Body: "Do it", Agent: "default", CreatedBy: "alice", SourceKey: "late " + name})
			if err != nil {
				t.Fatal(err)
			}
			if got := stream.next().message; got.JobId != job.ID {
				t.Fatalf("message after the timeouts = %v, want %s", got, job.ID)
			}
		})
	}
}

func TestStreamsEndWhenTheServerShutsDown(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	stores := openTestStores(t)
	server, err := New(testConfig(), stores, testFactory(), "v", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	token, err := stores.Identity.CreateToken(t.Context(), "runner-1", identity.RoleAll)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	listening := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, RoleAll, func(address net.Addr) { listening <- address }) }()
	address := <-listening
	client := jidokav1connect.NewJobServiceClient(http.DefaultClient, "http://"+address.String()+"/api")

	jobs := readStream(t, func(ctx context.Context) (*connect.ServerStreamForClient[jidokav1.WatchJobsResponse], error) {
		return client.WatchJobs(ctx, withToken(connect.NewRequest(&jidokav1.WatchJobsRequest{}), token))
	})
	jobs.next()

	started := time.Now()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve = %v", err)
		}
	case <-time.After(arrives):
		t.Fatal("the server did not stop while a stream was open")
	}
	if err := jobs.ends(); codeOf(err) != connect.CodeUnavailable {
		t.Fatalf("the stream ended with %v, want UNAVAILABLE", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("shutting down took %v", elapsed)
	}
}

// A watch answers to the same access as a call: once its token is revoked,
// it ends instead of sending the next change.
func TestAWatchEndsOnceItsTokenIsRevoked(t *testing.T) {
	f := newFixture(t)
	job := f.newJob(t, "watched")
	reader := func(name string) string {
		t.Helper()
		token, err := f.identity.CreateScopedToken(t.Context(), name, identity.RoleOperator, identity.ScopeRead, identity.Maker{})
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	one, all := reader("job-watcher"), reader("board-watcher")
	jobStream := readStream(t, func(ctx context.Context) (*connect.ServerStreamForClient[jidokav1.WatchJobResponse], error) {
		return f.streamClient().WatchJob(ctx, withToken(connect.NewRequest(&jidokav1.WatchJobRequest{JobId: job.ID}), one))
	})
	boardStream := readStream(t, func(ctx context.Context) (*connect.ServerStreamForClient[jidokav1.WatchJobsResponse], error) {
		return f.streamClient().WatchJobs(ctx, withToken(connect.NewRequest(&jidokav1.WatchJobsRequest{}), all))
	})
	jobStream.next()
	boardStream.next()

	for _, name := range []string{"job-watcher", "board-watcher"} {
		if err := f.identity.RevokeToken(t.Context(), name); err != nil {
			t.Fatal(err)
		}
	}
	f.flip(t, job)
	for name, err := range map[string]error{"WatchJob": jobStream.ends(), "WatchJobs": boardStream.ends()} {
		if connect.CodeOf(err) != connect.CodeUnauthenticated {
			t.Errorf("%s after its token was revoked: %v", name, err)
		}
	}
}
