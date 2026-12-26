package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
)

type connectionKey struct{}

func breakConnection(ctx context.Context) {
	connection := ctx.Value(connectionKey{}).(*net.TCPConn)
	_ = connection.SetLinger(0)
	_ = connection.Close()
}

type breaker struct{ left atomic.Int64 }

func (b *breaker) hit(ctx context.Context) bool {
	if b.left.Add(-1) < 0 {
		return false
	}
	breakConnection(ctx)
	return true
}

type breakingBody struct {
	io.ReadCloser
	ctx     context.Context
	breaker *breaker
	read    int
	broken  bool
}

func (b *breakingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.read += n; b.read > 1<<20 && !b.broken {
		b.broken = b.breaker.hit(b.ctx)
	}
	return n, err
}

type breakingServer struct {
	*httptest.Server
	opening, sending breaker
}

func serveBreaking(t *testing.T, transport string, plane *fakeControlPlane) *breakingServer {
	t.Helper()
	server := &breakingServer{}
	handler := plane.Handler()
	server.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if server.opening.hit(r.Context()) {
			return
		}
		r.Body = &breakingBody{ReadCloser: r.Body, ctx: r.Context(), breaker: &server.sending}
		handler.ServeHTTP(w, r)
	}))
	server.Config.ConnContext = func(ctx context.Context, connection net.Conn) context.Context {
		return context.WithValue(ctx, connectionKey{}, connection)
	}
	server.Config.Protocols = new(http.Protocols)
	server.Config.Protocols.SetHTTP1(true)
	server.Config.Protocols.SetUnencryptedHTTP2(transport == "stream")
	server.Start()
	t.Cleanup(server.Close)
	return server
}

func quietDaemon(t *testing.T, url string, executor Executor) *daemon {
	t.Helper()
	d := testDaemon(t, url, 1, executor)
	d.heartbeatInterval, d.eventInterval = time.Hour, time.Hour
	return d
}

func TestAResultArrivesAfterItsConnectionBroke(t *testing.T) {
	const breaks = 3
	result := runnerv1.Completion{
		State:      "failed",
		Patch:      make([]byte, 4<<20),
		Tokens:     new(int64(1200)),
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "lint"},
		PushHeld:   &runnerv1.PushHeld{},
	}
	for transport := range transports {
		for name, arm := range map[string]func(*breakingServer, *breaker){
			"while it was sent": func(server *breakingServer, _ *breaker) { server.sending.left.Store(breaks) },
			"before the answer": func(_ *breakingServer, answering *breaker) { answering.left.Store(breaks) },
		} {
			t.Run(transport+", "+name, func(t *testing.T) {
				plane := newFakeControlPlane(fixtureRun)
				var answering breaker
				plane.complete = func(ctx context.Context, completion runnerv1.Completion) runnerv1.Ack {
					if answering.hit(ctx) {
						return runnerv1.Ack{}
					}
					return plane.record(completion)
				}
				server := serveBreaking(t, transport, plane)
				arm(server, &answering)
				run(t, quietDaemon(t, server.URL, executorFunc(func(context.Context, runnerv1.RunRequest) runnerv1.Completion { return result })))

				waitDone(t, plane)
				got := plane.completion(fixtureRun)
				if got.State != "failed" || len(got.Patch) != len(result.Patch) || got.Tokens == nil || *got.Tokens != 1200 || got.Checkpoint == nil || got.Checkpoint.FailedStep != "lint" || got.PushHeld == nil {
					t.Fatalf("the result arrived without a part: state %q, a patch of %d bytes, tokens %v, checkpoint %v, held push %v", got.State, len(got.Patch), got.Tokens, got.Checkpoint, got.PushHeld)
				}
			})
		}
	}
}

func TestAResultArrivesWhenTheNextStreamBreaksWhileItOpens(t *testing.T) {
	plane := newFakeControlPlane(fixtureRun)
	server := serveBreaking(t, "stream", plane)
	var answering breaker
	answering.left.Store(1)
	plane.complete = func(ctx context.Context, completion runnerv1.Completion) runnerv1.Ack {
		if answering.left.Load() > 0 {
			server.opening.left.Store(3)
		}
		if answering.hit(ctx) {
			return runnerv1.Ack{}
		}
		return plane.record(completion)
	}
	run(t, quietDaemon(t, server.URL, executorFunc(succeed)))

	waitDone(t, plane)
	if got := plane.completion(fixtureRun).State; got != "succeeded" {
		t.Fatalf("state = %q", got)
	}
}

func TestTheLastOutputArrivesAfterItsConnectionBroke(t *testing.T) {
	for transport := range transports {
		t.Run(transport, func(t *testing.T) {
			plane := newFakeControlPlane(fixtureRun)
			var answering breaker
			answering.left.Store(3)
			var mu sync.Mutex
			var arrived []int64
			plane.store = func(ctx context.Context, events runnerv1.Events) runnerv1.Ack {
				if answering.hit(ctx) {
					return runnerv1.Ack{}
				}
				mu.Lock()
				defer mu.Unlock()
				for _, raw := range events.Events {
					var event runnerv1.RunEvent
					_ = json.Unmarshal(raw, &event)
					arrived = append(arrived, event.Sequence)
				}
				return stored(events)
			}
			server := serveBreaking(t, transport, plane)
			var directory string
			daemon := quietDaemon(t, server.URL, executorFunc(func(ctx context.Context, request runnerv1.RunRequest) runnerv1.Completion {
				events, err := OpenEventLog(directory, request.RunID)
				if err != nil {
					t.Error(err)
					return runnerv1.Completion{State: "failed"}
				}
				if err := errors.Join(events.Append(runnerv1.RunEvent{Type: "step.started"}), events.Append(runnerv1.RunEvent{Type: "step.ended"}), events.Close()); err != nil {
					t.Error(err)
				}
				return succeed(ctx, request)
			}))
			directory = daemon.dataDirectory
			run(t, daemon)

			waitDone(t, plane)
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(arrived, []int64{1, 2}) {
				t.Fatalf("events %v arrived, want 1 and 2", arrived)
			}
		})
	}
}

func TestAResultTakenBeforeItsConnectionBrokeIsSentNoMoreOnceItIsRefused(t *testing.T) {
	for transport := range transports {
		t.Run(transport, func(t *testing.T) {
			plane := newFakeControlPlane(fixtureRun, secondRun)
			var tries atomic.Int64
			plane.complete = func(ctx context.Context, completion runnerv1.Completion) runnerv1.Ack {
				if completion.RunID == secondRun {
					return plane.record(completion)
				}
				if tries.Add(1) == 1 {
					breakConnection(ctx)
					return runnerv1.Ack{}
				}
				return runnerv1.Ack{RunID: completion.RunID, Of: runnerv1.AckCompletion, Error: "run is not active"}
			}
			run(t, quietDaemon(t, serveBreaking(t, transport, plane).URL, executorFunc(succeed)))

			if id := waitDone(t, plane); id != secondRun {
				t.Fatalf("completed %q", id)
			}
			if tries.Load() != 2 {
				t.Fatalf("the result was sent %d times, want once more after the break and not after the refusal", tries.Load())
			}
		})
	}
}

func TestAResultWhoseConnectionAlwaysBreaksIsGivenUp(t *testing.T) {
	for transport := range transports {
		t.Run(transport, func(t *testing.T) {
			plane := newFakeControlPlane(fixtureRun, secondRun)
			var tries atomic.Int64
			plane.complete = func(ctx context.Context, completion runnerv1.Completion) runnerv1.Ack {
				if completion.RunID == secondRun {
					return plane.record(completion)
				}
				tries.Add(1)
				breakConnection(ctx)
				return runnerv1.Ack{}
			}
			daemon := quietDaemon(t, serveBreaking(t, transport, plane).URL, executorFunc(succeed))
			daemon.retryTimeout = 200 * time.Millisecond
			run(t, daemon)

			if id := waitDone(t, plane); id != secondRun {
				t.Fatalf("completed %q", id)
			}
			if tries.Load() < 2 {
				t.Fatalf("the result was sent %d times, want it tried again until its time was over", tries.Load())
			}
		})
	}
}

func TestAStoppedRunnerDoesNotGoOnSendingAResultWhoseConnectionBreaks(t *testing.T) {
	for transport := range transports {
		t.Run(transport, func(t *testing.T) {
			plane := newFakeControlPlane(fixtureRun)
			var tries atomic.Int64
			plane.complete = func(ctx context.Context, _ runnerv1.Completion) runnerv1.Ack {
				tries.Add(1)
				breakConnection(ctx)
				return runnerv1.Ack{}
			}
			daemon := quietDaemon(t, serveBreaking(t, transport, plane).URL, executorFunc(succeed))
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			stopped := make(chan struct{})
			go func() { daemon.run(ctx); close(stopped) }()

			waitFor(t, func() bool { return tries.Load() >= 2 })
			stop()
			before := tries.Load()
			select {
			case <-stopped:
			case <-time.After(10 * time.Second):
				t.Fatal("the runner did not stop")
			}
			if after := tries.Load(); after > before+1 {
				t.Fatalf("the result was sent %d times after the stop, want at most once", after-before)
			}
		})
	}
}
