package controlplane

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

type testStream struct {
	t        *testing.T
	stream   *connect.BidiStreamForClient[runnerv1.RunnerMessage, runnerv1.ControlMessage]
	received chan runnerv1.ControlMessage
	ended    chan error
}

// h2c speaks HTTP/2 in the clear, as a runner does to a control plane at an
// http:// address.
var h2c = func() *http.Client {
	var protocols http.Protocols
	protocols.SetUnencryptedHTTP2(true)
	return &http.Client{Transport: &http.Transport{Protocols: &protocols}}
}()

func openStream(t *testing.T, base, token string, hello runnerv1.Hello) *testStream {
	t.Helper()
	client := connect.NewClient[runnerv1.RunnerMessage, runnerv1.ControlMessage](h2c, base+"/api"+runnerv1.ConnectProcedure, connect.WithCodec(runnerv1.Codec{}))
	stream := client.CallBidiStream(t.Context())
	stream.RequestHeader().Set("Authorization", "Bearer "+token)
	// A cancelled context does not end a stream whose request is still open;
	// closing both sides does.
	t.Cleanup(func() {
		_ = stream.CloseRequest()
		_ = stream.CloseResponse()
	})
	s := &testStream{t: t, stream: stream, received: make(chan runnerv1.ControlMessage, 16), ended: make(chan error, 1)}
	go func() {
		for {
			message, err := stream.Receive()
			if err != nil {
				s.ended <- err
				return
			}
			s.received <- *message
		}
	}()
	s.send(runnerv1.RunnerMessage{Hello: &hello})
	return s
}

func (s *testStream) send(message runnerv1.RunnerMessage) {
	s.t.Helper()
	// A send fails when the stream has ended; receive and end say why.
	_ = s.stream.Send(&message)
}

func (s *testStream) receive(d time.Duration) runnerv1.ControlMessage {
	s.t.Helper()
	select {
	case message := <-s.received:
		return message
	case err := <-s.ended:
		s.t.Fatalf("the stream ended: %v", err)
	case <-time.After(d):
		s.t.Fatalf("no message within %v", d)
	}
	return runnerv1.ControlMessage{}
}

func (s *testStream) quiet(d time.Duration) {
	s.t.Helper()
	select {
	case message := <-s.received:
		s.t.Fatalf("unexpected message %+v", message)
	case <-time.After(d):
	}
}

func (s *testStream) end(d time.Duration) error {
	s.t.Helper()
	for {
		select {
		case <-s.received:
		case err := <-s.ended:
			return err
		case <-time.After(d):
			s.t.Fatalf("the stream did not end within %v", d)
			return nil
		}
	}
}

func (f *fixture) welcomed(t *testing.T, token string, hello runnerv1.Hello) *testStream {
	t.Helper()
	stream := openStream(t, f.http.URL, token, hello)
	if message := stream.receive(5 * time.Second); message.Welcome == nil {
		t.Fatalf("first message = %+v, want a welcome", message)
	}
	return stream
}

func (f *fixture) queueJob(t *testing.T, key string) jobstore.Job {
	t.Helper()
	job, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "api", Repo: "owner/repo", Title: "T", Body: "Do it", Agent: "default", CreatedBy: "alice", SourceKey: key})
	if err != nil {
		t.Fatal(err)
	}
	advance(t, f.server.engine, job.ID)
	return job
}

func TestAStreamWelcomesItsRunnerAndRecordsIt(t *testing.T) {
	f := newFixture(t)
	f.welcomed(t, f.token, runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Kind: "local", Slots: 2})
	fleet := f.listRunners(t, f.token)
	if len(fleet.Runners) != 1 || fleet.Runners[0].Name != "runner-1" || fleet.Runners[0].Kind != "local" || fleet.Runners[0].Slots != 2 {
		t.Fatalf("runners = %v", fleet.Runners)
	}
}

func TestAStreamSendsARunAsSoonAsOneIsQueued(t *testing.T) {
	f := newFixture(t)
	stream := f.welcomed(t, f.token, stepsHello)
	stream.send(runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}})
	stream.quiet(100 * time.Millisecond)
	job := f.queueJob(t, "k")
	run := stream.receive(f.server.runnerBackstop / 2).Run
	if run == nil || run.JobID != job.ID {
		t.Fatalf("run = %+v, want one of job %s", run, job.ID)
	}
}

// Each Ready is answered with at most one run, so a runner never gets more
// runs than it has free slots.
func TestAStreamSendsOneRunForEachReady(t *testing.T) {
	f := newFixture(t)
	first, second := f.queueJob(t, "first"), f.queueJob(t, "second")
	stream := f.welcomed(t, f.token, stepsHello)
	stream.send(runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}})
	if run := stream.receive(5 * time.Second).Run; run == nil || run.JobID != first.ID {
		t.Fatalf("run = %+v, want one of job %s", run, first.ID)
	}
	stream.quiet(100 * time.Millisecond)
	stream.send(runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}})
	if run := stream.receive(5 * time.Second).Run; run == nil || run.JobID != second.ID {
		t.Fatalf("run = %+v, want one of job %s", run, second.ID)
	}
}

func TestAStreamCancelsAHeldRunAsSoonAsItsJobIsCancelled(t *testing.T) {
	f := newFixture(t)
	f.queueJob(t, "k")
	stream := f.welcomed(t, f.token, stepsHello)
	stream.send(runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}})
	run := stream.receive(5 * time.Second).Run
	if run == nil {
		t.Fatal("no run")
	}
	if _, err := f.cancelJob(t, run.JobID, f.token); err != nil {
		t.Fatal(err)
	}
	if cancel := stream.receive(f.server.runnerBackstop / 2).Cancel; cancel == nil || cancel.RunID != run.RunID {
		t.Fatalf("cancel = %+v, want one of run %s", cancel, run.RunID)
	}
}

// A runner learns of a run it held before its stream broke through the
// heartbeat, so a new stream stops that run too once its job is cancelled.
func TestAStreamCancelsARunItLearnedOfFromAHeartbeat(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	stream := f.welcomed(t, f.token, stepsHello)
	stream.send(runnerv1.RunnerMessage{Heartbeat: &runnerv1.Heartbeat{RunID: run.RunID}})
	stream.quiet(100 * time.Millisecond)
	if _, err := f.cancelJob(t, run.JobID, f.token); err != nil {
		t.Fatal(err)
	}
	if cancel := stream.receive(f.server.runnerBackstop / 2).Cancel; cancel == nil || cancel.RunID != run.RunID {
		t.Fatalf("cancel = %+v, want one of run %s", cancel, run.RunID)
	}
}

func TestAStreamAcknowledgesEventsAndTheCompletion(t *testing.T) {
	f := newFixture(t)
	f.queueJob(t, "k")
	stream := f.welcomed(t, f.token, stepsHello)
	stream.send(runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}})
	run := stream.receive(5 * time.Second).Run
	if run == nil {
		t.Fatal("no run")
	}
	// No heartbeat: the stream answers each message on its own, so a heartbeat
	// answered after the completion would bring a Cancel before its Ack.
	event, _ := json.Marshal(runnerv1.RunEvent{Sequence: 1, Type: "agent.message"})
	stream.send(runnerv1.RunnerMessage{Events: &runnerv1.Events{RunID: run.RunID, Events: []json.RawMessage{event}}})
	if ack := stream.receive(5 * time.Second).Ack; ack == nil || *ack != (runnerv1.Ack{RunID: run.RunID, Of: runnerv1.AckEvents, Cursor: 1}) {
		t.Fatalf("ack = %+v", ack)
	}
	completion := runnerv1.Completion{RunID: run.RunID, State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}}
	stream.send(runnerv1.RunnerMessage{Completion: &completion})
	if ack := stream.receive(5 * time.Second).Ack; ack == nil || *ack != (runnerv1.Ack{RunID: run.RunID, Of: runnerv1.AckCompletion}) {
		t.Fatalf("ack = %+v", ack)
	}
	assertJobState(t, f, *run, string(jobs.Done))
	// The run's own end does not come back as a Cancel.
	stream.quiet(100 * time.Millisecond)
}

// A runner that sends faster than it is answered waits, and each message is
// still answered.
func TestAStreamAnswersABoundedNumberOfMessagesAtOnce(t *testing.T) {
	// SQLite has one connection, and holding it keeps every answer waiting for it.
	db := databasetest.OpenSQLite(t)
	f := newFixtureOn(t, storesOn(t, db))
	stream := f.welcomed(t, f.token, stepsHello)
	held, err := db.Pool().Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	waited := db.Pool().Stats().WaitCount
	const sent, bound = 200, 32
	for i := range sent {
		stream.send(runnerv1.RunnerMessage{Heartbeat: &runnerv1.Heartbeat{RunID: fmt.Sprintf("run_%024x", i)}})
	}
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if waiting := db.Pool().Stats().WaitCount - waited; waiting > bound {
			t.Fatalf("%d answers wait for the database at once, want at most %d", waiting, bound)
		}
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	for range sent {
		if message := stream.receive(5 * time.Second); message.Cancel == nil {
			t.Fatalf("message = %+v, want a Cancel for a run the runner does not hold", message)
		}
	}
}

func TestAStreamAnswersItsRunnerWhileItLooksForARun(t *testing.T) {
	f := newFixture(t)
	f.queueJob(t, "k")
	looking, release := make(chan struct{}), make(chan struct{})
	f.server.engine.ProjectCaps = func(context.Context) (jobstore.ProjectCaps, error) {
		looking <- struct{}{}
		<-release
		return nil, nil
	}
	stream := f.welcomed(t, f.token, stepsHello)
	stream.send(runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}})
	select {
	case <-looking:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream did not look for a run")
	}
	stream.send(runnerv1.RunnerMessage{Heartbeat: &runnerv1.Heartbeat{RunID: fmt.Sprintf("run_%024x", 1)}})
	if message := stream.receive(5 * time.Second); message.Cancel == nil {
		t.Fatalf("message = %+v, want a Cancel for a run the runner does not hold", message)
	}
	close(release)
	if message := stream.receive(5 * time.Second); message.Run == nil {
		t.Fatalf("message = %+v, want the queued run", message)
	}
}

func TestAStreamIsOpenOnlyToARunnerToken(t *testing.T) {
	f := newFixture(t)
	operator := f.newToken(t, "alice", identity.RoleOperator)
	for token, want := range map[string]connect.Code{"": connect.CodeUnauthenticated, "wrong": connect.CodeUnauthenticated, operator: connect.CodePermissionDenied} {
		if err := openStream(t, f.http.URL, token, stepsHello).end(5 * time.Second); connect.CodeOf(err) != want {
			t.Fatalf("token %q: err = %v, want %s", token, err, want)
		}
	}
}

func TestAStreamStartsWithAHello(t *testing.T) {
	f := newFixture(t)
	stream := f.welcomed(t, f.token, stepsHello)
	stream.send(runnerv1.RunnerMessage{Hello: &stepsHello})
	if err := stream.end(5 * time.Second); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a second hello: err = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := connect.NewClient[runnerv1.RunnerMessage, runnerv1.ControlMessage](h2c, f.http.URL+"/api"+runnerv1.ConnectProcedure, connect.WithCodec(runnerv1.Codec{}))
	ready := client.CallBidiStream(ctx)
	ready.RequestHeader().Set("Authorization", "Bearer "+f.token)
	_ = ready.Send(&runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}})
	if _, err := ready.Receive(); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a Ready first: err = %v", err)
	}
}

func TestAStreamEndsOnceItsTokenIsRevoked(t *testing.T) {
	f := newFixture(t)
	f.server.runnerBackstop = 20 * time.Millisecond
	token := f.newToken(t, "runner-2", identity.RoleRunner)
	stream := f.welcomed(t, token, stepsHello)
	if _, err := f.revokeToken("runner-2", f.token); err != nil {
		t.Fatal(err)
	}
	if err := stream.end(5 * time.Second); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("err = %v, want unauthenticated", err)
	}
}

func TestServeHoldsARunnerStreamAndEndsItOnShutdown(t *testing.T) {
	fakegh.Install(t, testConfig().GitHub.Handle)
	stores := openTestStores(t)
	server, err := New(testConfig(), stores, testFactory(), "v", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	token, err := stores.Identity.CreateToken(t.Context(), "runner-1", identity.RoleRunner)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	listening := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, RoleAll, func(address net.Addr) { listening <- address }) }()
	stream := openStream(t, "http://"+(<-listening).String(), token, stepsHello)
	if message := stream.receive(5 * time.Second); message.Welcome == nil {
		t.Fatalf("first message = %+v, want a welcome", message)
	}
	cancel()
	if err := stream.end(10 * time.Second); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("the stream ended with %v, want unavailable", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not stop")
	}
}
