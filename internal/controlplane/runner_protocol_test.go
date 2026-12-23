package controlplane_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func TestARunnerIsGivenNoRunWhenNoneIsQueued(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	if run := p.NewRunner(t, "runner-1").Look(t); run != nil {
		t.Fatalf("run = %+v", run)
	}
}

func TestAHelloRecordsTheRunnerAndItsRunIsNamedAfterItsToken(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := p.StartJob(t, planetest.NewJob("k"))
	run := p.NewRunner(t, "runner-1").Next(t)
	if listed := p.Job(t, job.Id).Runs; len(listed) != 1 || listed[0].Id != run.RunID || listed[0].Runner != "runner-1" {
		t.Fatalf("runs = %v", listed)
	}
	fleet := planetest.Must(t, p.Operator.Runners.ListRunners, &jidokav1.ListRunnersRequest{})
	if len(fleet.Runners) != 1 || fleet.Runners[0].Name != "runner-1" || !slices.Equal(fleet.Runners[0].Harnesses, []string{"steps"}) {
		t.Fatalf("runners = %v", fleet.Runners)
	}
}

func TestARunnerThatDoesNotSayItsIsolationGetsOnlyJobsThatNeedNone(t *testing.T) {
	work := []runnerv1.Step{{Name: "work", Run: "echo hi"}}
	p := planetest.Start(t, planetest.Options{Factory: planetest.Pipelines(
		factory.Pipeline{Name: "sealed", Isolation: runnerv1.IsolationProcess, Steps: work},
		factory.Pipeline{Name: "default", Steps: work},
	)})
	for _, pipeline := range []string{"sealed", "default"} {
		request := planetest.NewJob(pipeline)
		request.Pipeline = pipeline
		p.Queued(t, p.StartJob(t, request).Id)
	}
	ask := func(runner *planetest.Runner, hello string) *runnerv1.RunRequest {
		t.Helper()
		answer := p.WithToken(runner.Token).Post(t, planetest.ExchangePath, []byte(`{"hello":`+hello+`,"messages":[{"ready":{}}]}`))
		var response runnerv1.ExchangeResponse
		if err := json.Unmarshal([]byte(answer.Body), &response); err != nil || answer.Status != http.StatusOK {
			t.Fatalf("exchange with hello %s = %d: %s", hello, answer.Status, answer.Body)
		}
		for _, message := range response.Messages {
			if message.Run != nil {
				return message.Run
			}
		}
		return nil
	}

	first := p.NewRunner(t, "runner-1")
	if run := ask(first, `{"harnesses":["steps"]}`); run == nil || run.Pipeline != "default" {
		t.Fatalf("a runner that does not say its isolation got %+v, want the default pipeline's run", run)
	}
	if run := ask(first, `{"harnesses":["steps"],"isolation":"titanium"}`); run != nil {
		t.Fatalf("a runner with an unknown isolation got %+v, want nothing", run)
	}
	if run := ask(p.NewRunner(t, "sandboxed"), `{"harnesses":["steps"],"isolation":"process"}`); run == nil || run.Pipeline != "sealed" {
		t.Fatalf("a runner with process isolation got %+v, want the sealed pipeline's run", run)
	}
}

func TestARunCarriesNoSecrets(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	p.StartJob(t, planetest.NewJob("k"))
	runner := p.NewRunner(t, "runner-1")
	body, err := json.Marshal(runner.Next(t))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), runner.Token) || strings.Contains(strings.ToLower(string(body)), "gh_token") {
		t.Fatalf("run carries a secret: %s", body)
	}
}

func TestAHeartbeatEventsAndACompletionCarryARunToItsEnd(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := p.StartJob(t, planetest.NewJob("k"))
	runner := p.NewRunner(t, "runner-1")
	run := runner.Next(t)
	if runner.Heartbeat(t, run.RunID) {
		t.Fatal("the heartbeat of a running run was answered with a cancel")
	}
	event, _ := json.Marshal(runnerv1.RunEvent{Sequence: 1, Type: "agent.message"})
	if ack := runner.SendEvents(t, run.RunID, event); ack != (runnerv1.Ack{RunID: run.RunID, Of: runnerv1.AckEvents, Cursor: 1}) {
		t.Fatalf("events ack = %+v", ack)
	}
	completion := runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}}
	if ack := runner.Report(t, run.RunID, completion); ack != (runnerv1.Ack{RunID: run.RunID, Of: runnerv1.AckCompletion}) {
		t.Fatalf("completion ack = %+v", ack)
	}
	p.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_DONE)

	if !runner.Heartbeat(t, run.RunID) {
		t.Fatal("the heartbeat of an ended run was not answered with a cancel")
	}
	for name, ack := range map[string]runnerv1.Ack{
		"completion": runner.Report(t, run.RunID, completion),
		"events":     runner.SendEvents(t, run.RunID, event),
	} {
		if ack.Error == "" || ack.Retry {
			t.Fatalf("%s after the end = %+v, want it refused for good", name, ack)
		}
	}
}

func TestARunnerMessageThatCannotSucceedIsRefusedForGood(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "runner-1")
	if !runner.Heartbeat(t, "run_missing") {
		t.Fatal("the heartbeat of an unknown run was not answered with a cancel")
	}
	p.StartJob(t, planetest.NewJob("k"))
	run := runner.Next(t)
	if ack := runner.Report(t, run.RunID, runnerv1.Completion{State: "exploded"}); ack.Error == "" || ack.Retry {
		t.Fatalf("a completion in an unknown state = %+v", ack)
	}
	gap, _ := json.Marshal(runnerv1.RunEvent{Sequence: 9, Type: "x"})
	if ack := runner.SendEvents(t, run.RunID, gap); ack.Error == "" || ack.Retry {
		t.Fatalf("events after a gap = %+v", ack)
	}
	huge := json.RawMessage(`{"sequence":1,"type":"x","data":"` + strings.Repeat("a", runnerv1.MaxRunEventBatchBytes) + `"}`)
	if ack := runner.SendEvents(t, run.RunID, huge); ack.Error == "" || ack.Retry {
		t.Fatalf("events larger than a batch may be = %+v", ack)
	}
	if answer := p.WithToken(runner.Token).Post(t, planetest.ExchangePath, map[string]any{"messages": []any{map[string]any{"completion": "not an object"}}}); answer.Status != http.StatusBadRequest {
		t.Fatalf("a malformed message = %d: %s", answer.Status, answer.Body)
	}
	for _, message := range []runnerv1.RunnerMessage{{}, {Hello: &runner.Hello}, {Ready: &runnerv1.Ready{}, Heartbeat: &runnerv1.Heartbeat{RunID: run.RunID}}} {
		if _, err := runner.Exchange(t, message); planetest.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("message %+v: err = %v", message, err)
		}
	}
}

func TestAHeartbeatOfACancelledRunIsAnsweredWithACancel(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	job := p.StartJob(t, planetest.NewJob("k"))
	runner := p.NewRunner(t, "runner-1")
	run := runner.Next(t)
	planetest.Must(t, p.Operator.Jobs.CancelJob, &jidokav1.CancelJobRequest{JobId: job.Id})
	if !runner.Heartbeat(t, run.RunID) {
		t.Fatal("the heartbeat of a cancelled run was not answered with a cancel")
	}
}

func TestAnExchangeWaitsForARunAndAnswersOnceOneIsQueued(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "runner-1")
	answered := make(chan *runnerv1.RunRequest, 1)
	go func() { answered <- runner.Ask(t, soon) }()
	select {
	case run := <-answered:
		t.Fatalf("answered before a run was queued: %+v", run)
	case <-time.After(2 * aMoment):
	}
	job := p.StartJob(t, planetest.NewJob("k"))
	select {
	case run := <-answered:
		if run == nil || run.JobID != job.Id {
			t.Fatalf("run = %+v, want one of job %s", run, job.Id)
		}
	case <-time.After(beforeTheNextLook):
		t.Fatal("the queue did not wake the exchange")
	}
}

func TestAnExchangeWaitsNoLongerThanItAskedTo(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "runner-1")
	start := time.Now()
	if run := runner.Ask(t, 50*time.Millisecond); run != nil {
		t.Fatalf("run = %+v, want none", run)
	}
	if waited := time.Since(start); waited < 50*time.Millisecond || waited > soon {
		t.Fatalf("waited %v, want about 50ms", waited)
	}
}

func TestARunnerIsRefusedWhenItClaimsMoreThanItsFirstHello(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	runner := p.NewRunner(t, "laptop")
	runner.Hello.Labels = []string{"linux"}
	if _, err := runner.Exchange(t); err != nil {
		t.Fatal(err)
	}
	runner.Hello.Labels = []string{"deploy", "linux"}
	_, err := runner.Exchange(t)
	if planetest.CodeOf(err) != connect.CodePermissionDenied || !strings.Contains(err.Error(), `label "deploy"`) || !strings.Contains(err.Error(), "Runners page") {
		t.Fatalf("err = %v", err)
	}
}
