package controlplane_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/runs"
)

const (
	soon              = 5 * time.Second
	beforeTheNextLook = 2500 * time.Millisecond
	aMoment           = 100 * time.Millisecond
)

func queueJob(t *testing.T, p *planetest.Plane, key string) *jidokav1.Job {
	t.Helper()
	job := p.StartJob(t, planetest.NewJob(key))
	p.Queued(t, job.Id)
	return job
}

func TestAStreamWelcomesItsRunnerAndRecordsIt(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "runner-1")
	runner.Hello = runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Kind: "local", Slots: 2}
	runner.Welcomed(t)
	fleet := planetest.Must(t, p.Operator.Runners.ListRunners, &jidokav1.ListRunnersRequest{})
	if len(fleet.Runners) != 1 || fleet.Runners[0].Name != "runner-1" || fleet.Runners[0].Kind != "local" || fleet.Runners[0].Slots != 2 {
		t.Fatalf("runners = %v", fleet.Runners)
	}
}

func TestAStreamSendsARunAsSoonAsOneIsQueued(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	stream := p.NewRunner(t, "runner-1").Welcomed(t)
	stream.Ready()
	stream.Quiet(aMoment)
	job := p.StartJob(t, planetest.NewJob("k"))
	if run := stream.Receive(beforeTheNextLook).Run; run == nil || run.JobID != job.Id {
		t.Fatalf("run = %+v, want one of job %s", run, job.Id)
	}
}

func TestAStreamSendsOneRunForEachReady(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	first, second := queueJob(t, p, "first"), queueJob(t, p, "second")
	stream := p.NewRunner(t, "runner-1").Welcomed(t)
	stream.Ready()
	if run := stream.Receive(soon).Run; run == nil || run.JobID != first.Id {
		t.Fatalf("run = %+v, want one of job %s", run, first.Id)
	}
	stream.Quiet(aMoment)
	stream.Ready()
	if run := stream.Receive(soon).Run; run == nil || run.JobID != second.Id {
		t.Fatalf("run = %+v, want one of job %s", run, second.Id)
	}
}

func TestAStreamCancelsAHeldRunAsSoonAsItsJobIsCancelled(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := queueJob(t, p, "k")
	stream := p.NewRunner(t, "runner-1").Welcomed(t)
	stream.Ready()
	run := stream.Receive(soon).Run
	if run == nil {
		t.Fatal("no run")
	}
	planetest.Must(t, p.Operator.Jobs.CancelJob, &jidokav1.CancelJobRequest{JobId: job.Id})
	if cancel := stream.Receive(beforeTheNextLook).Cancel; cancel == nil || cancel.RunID != run.RunID {
		t.Fatalf("cancel = %+v, want one of run %s", cancel, run.RunID)
	}
}

func TestAStreamCancelsARunItLearnedOfFromAHeartbeat(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := p.StartJob(t, planetest.NewJob("k"))
	runner := p.NewRunner(t, "runner-1")
	run := runner.Next(t)
	stream := runner.Welcomed(t)
	stream.Send(runnerv1.RunnerMessage{Heartbeat: &runnerv1.Heartbeat{RunID: run.RunID}})
	stream.Quiet(aMoment)
	planetest.Must(t, p.Operator.Jobs.CancelJob, &jidokav1.CancelJobRequest{JobId: job.Id})
	if cancel := stream.Receive(beforeTheNextLook).Cancel; cancel == nil || cancel.RunID != run.RunID {
		t.Fatalf("cancel = %+v, want one of run %s", cancel, run.RunID)
	}
}

func TestAStreamAcknowledgesEventsAndTheCompletion(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := queueJob(t, p, "k")
	stream := p.NewRunner(t, "runner-1").Welcomed(t)
	stream.Ready()
	run := stream.Receive(soon).Run
	if run == nil {
		t.Fatal("no run")
	}
	event, _ := json.Marshal(runnerv1.RunEvent{Sequence: 1, Type: "agent.message"})
	stream.Send(runnerv1.RunnerMessage{Events: &runnerv1.Events{RunID: run.RunID, Events: []json.RawMessage{event}}})
	if ack := stream.Receive(soon).Ack; ack == nil || *ack != (runnerv1.Ack{RunID: run.RunID, Of: runnerv1.AckEvents, Cursor: 1}) {
		t.Fatalf("ack = %+v", ack)
	}
	completion := runnerv1.Completion{RunID: run.RunID, State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}}
	stream.Send(runnerv1.RunnerMessage{Completion: &completion})
	if ack := stream.Receive(soon).Ack; ack == nil || *ack != (runnerv1.Ack{RunID: run.RunID, Of: runnerv1.AckCompletion}) {
		t.Fatalf("ack = %+v", ack)
	}
	p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_DONE)
	stream.Quiet(aMoment)
}

func TestAStreamAnswersABoundedNumberOfMessagesAtOnce(t *testing.T) {
	// SQLite has one connection, and holding it keeps every answer waiting for it.
	p := planetest.Start(t, planetest.Options{SQLite: true})
	pool := p.Stores.Database.Pool()
	stream := p.NewRunner(t, "runner-1").Welcomed(t)
	held, err := pool.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	waited := pool.Stats().WaitCount
	const sent, bound = 200, 32
	for i := range sent {
		stream.Send(runnerv1.RunnerMessage{Heartbeat: &runnerv1.Heartbeat{RunID: fmt.Sprintf("run_%024x", i)}})
	}
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if waiting := pool.Stats().WaitCount - waited; waiting > bound {
			t.Fatalf("%d answers wait for the database at once, want at most %d", waiting, bound)
		}
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	for range sent {
		if message := stream.Receive(soon); message.Cancel == nil {
			t.Fatalf("message = %+v, want a Cancel for a run the runner does not hold", message)
		}
	}
}

func TestAStreamAnswersItsRunnerWhileItLooksForARun(t *testing.T) {
	looking, held := make(chan struct{}, 1), make(chan struct{})
	release := sync.OnceFunc(func() { close(held) })
	github := forgetest.New()
	github.StepTokenFunc = func(context.Context, forge.RepoRef, forge.TokenScope) (string, error) {
		select {
		case looking <- struct{}{}:
		default:
		}
		<-held
		return "token", nil
	}
	p := planetest.Start(t, planetest.Options{Forges: github.Forges()})
	defer release()
	queueJob(t, p, "k")
	stream := p.NewRunner(t, "runner-1").Welcomed(t)
	stream.Ready()
	select {
	case <-looking:
	case <-time.After(soon):
		t.Fatal("the stream did not look for a run")
	}
	stream.Send(runnerv1.RunnerMessage{Heartbeat: &runnerv1.Heartbeat{RunID: fmt.Sprintf("run_%024x", 1)}})
	if message := stream.Receive(soon); message.Cancel == nil {
		t.Fatalf("message = %+v, want a Cancel for a run the runner does not hold", message)
	}
	release()
	if message := stream.Receive(soon); message.Run == nil {
		t.Fatalf("message = %+v, want the queued run", message)
	}
}

func TestAStreamIsOpenOnlyToARunnerToken(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	for token, want := range map[string]connect.Code{"": connect.CodeUnauthenticated, "wrong": connect.CodeUnauthenticated, p.Operator.Token: connect.CodePermissionDenied} {
		runner := p.RunnerWith("nobody", token)
		if err := runner.Connect(t, runnerv1.RunnerMessage{Hello: &runner.Hello}).End(); connect.CodeOf(err) != want {
			t.Fatalf("token %q: err = %v, want %s", token, err, want)
		}
	}
}

func TestAStreamStartsWithAHello(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "runner-1")
	stream := runner.Welcomed(t)
	stream.Send(runnerv1.RunnerMessage{Hello: &runner.Hello})
	if err := stream.End(); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a second hello: err = %v", err)
	}
	if err := runner.Connect(t, runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}}).End(); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a Ready first: err = %v", err)
	}
}

func TestAStreamEndsOnceItsTokenIsRevoked(t *testing.T) {
	p := planetest.Start(t, planetest.Options{Intervals: controlplane.Intervals{Runners: 20 * time.Millisecond}})
	stream := p.NewRunner(t, "runner-2").Welcomed(t)
	planetest.Must(t, p.Operator.Tokens.RevokeToken, &jidokav1.RevokeTokenRequest{Name: "runner-2"})
	if err := stream.End(); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("err = %v, want unauthenticated", err)
	}
}

func TestServeHoldsARunnerStreamAndEndsItOnShutdown(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	stream := p.NewRunner(t, "runner-1").Welcomed(t)
	stopped := make(chan error, 1)
	go func() { stopped <- p.Stop() }()
	if err := stream.End(); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("the stream ended with %v, want unavailable", err)
	}
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not stop")
	}
}

func TestEveryWaitingRunnerGetsARunThoughOnlySomeLookAtOnce(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	const runners = 6
	var streams []*planetest.RunnerStream
	for i := range runners {
		stream := p.NewRunner(t, fmt.Sprintf("runner-%d", i+1)).Welcomed(t)
		stream.Ready()
		streams = append(streams, stream)
	}
	streams[0].Quiet(aMoment)
	jobs := map[string]bool{}
	for i := range streams {
		jobs[p.StartJob(t, planetest.NewJob(fmt.Sprintf("k%d", i))).Id] = true
	}
	for i, stream := range streams {
		run := stream.Receive(beforeTheNextLook).Run
		if run == nil || !jobs[run.JobID] {
			t.Fatalf("runner %d: run = %+v, want one of jobs %v", i+1, run, jobs)
		}
		delete(jobs, run.JobID)
	}
}

func TestAStreamClaimsARunForEachWaitingReadyAtOnce(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	jobs := map[string]bool{}
	for i := range 4 {
		jobs[queueJob(t, p, fmt.Sprintf("k%d", i)).Id] = true
	}
	stream := p.NewRunner(t, "runner-1").Welcomed(t)
	for range 3 {
		stream.Ready()
	}
	for range 3 {
		run := stream.Receive(soon).Run
		if run == nil || !jobs[run.JobID] {
			t.Fatalf("run = %+v, want one of jobs %v", run, jobs)
		}
		delete(jobs, run.JobID)
	}
	stream.Quiet(2 * aMoment)
}
