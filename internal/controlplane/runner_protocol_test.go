package controlplane

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// exchangePath is where a runner calls the long poll.
const exchangePath = "/api" + runnerv1.ExchangeProcedure

// stepsHello is the hello of a runner that runs steps and did not look for
// agent harnesses.
var stepsHello = runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}}

// exchangeAt makes one exchange with the control plane at base as the runner
// with token.
func exchangeAt(ctx context.Context, base, token string, request runnerv1.ExchangeRequest) (runnerv1.ExchangeResponse, error) {
	client := connect.NewClient[runnerv1.ExchangeRequest, runnerv1.ExchangeResponse](http.DefaultClient, base+exchangePath, connect.WithCodec(runnerv1.Codec{}))
	call := connect.NewRequest(&request)
	call.Header().Set("Authorization", "Bearer "+token)
	response, err := client.CallUnary(ctx, call)
	if err != nil {
		return runnerv1.ExchangeResponse{}, err
	}
	return *response.Msg, nil
}

// exchange sends messages in one exchange that does not wait. Like call, it
// then runs the delivery pass that a commit wakes in Serve.
func (f *fixture) exchange(t *testing.T, token string, hello runnerv1.Hello, messages ...runnerv1.RunnerMessage) (runnerv1.ExchangeResponse, error) {
	t.Helper()
	response, err := exchangeAt(t.Context(), f.http.URL, token, runnerv1.ExchangeRequest{Hello: hello, Messages: messages})
	if err := f.server.engine.Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}
	return response, err
}

func (f *fixture) mustExchange(t *testing.T, token string, hello runnerv1.Hello, messages ...runnerv1.RunnerMessage) runnerv1.ExchangeResponse {
	t.Helper()
	response, err := f.exchange(t, token, hello, messages...)
	if err != nil {
		t.Fatalf("exchange: %v", err)
	}
	return response
}

// nextRun asks for a run as the runner with token, and returns the run it is
// given, or nil when none is queued that it can take.
func (f *fixture) nextRun(t *testing.T, token string, hello runnerv1.Hello) *runnerv1.RunRequest {
	t.Helper()
	for _, answer := range f.mustExchange(t, token, hello, runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}}).Messages {
		if answer.Run != nil {
			return answer.Run
		}
	}
	return nil
}

// mustNextRun is nextRun for a test that queued a run the runner can take.
func (f *fixture) mustNextRun(t *testing.T, token string, hello runnerv1.Hello) runnerv1.RunRequest {
	t.Helper()
	run := f.nextRun(t, token, hello)
	if run == nil {
		t.Fatal("the runner was given no run")
	}
	return *run
}

// heartbeat renews a run's lease, and reports whether the control plane told
// the runner to stop the run.
func (f *fixture) heartbeat(t *testing.T, token, runID string) bool {
	t.Helper()
	for _, answer := range f.mustExchange(t, token, stepsHello, runnerv1.RunnerMessage{Heartbeat: &runnerv1.Heartbeat{RunID: runID}}).Messages {
		if answer.Cancel != nil && answer.Cancel.RunID == runID {
			return true
		}
	}
	return false
}

// sendEvents sends a run's events and returns the control plane's answer.
func (f *fixture) sendEvents(t *testing.T, token, runID string, events ...json.RawMessage) runnerv1.Ack {
	t.Helper()
	return f.ack(t, token, runnerv1.RunnerMessage{Events: &runnerv1.Events{RunID: runID, Events: events}})
}

// complete reports the end of a run and returns the control plane's answer.
func (f *fixture) complete(t *testing.T, token, runID string, completion runnerv1.Completion) runnerv1.Ack {
	t.Helper()
	completion.RunID = runID
	return f.ack(t, token, runnerv1.RunnerMessage{Completion: &completion})
}

// mustComplete is complete for a test that expects the completion recorded.
func (f *fixture) mustComplete(t *testing.T, token, runID string, completion runnerv1.Completion) {
	t.Helper()
	if ack := f.complete(t, token, runID, completion); ack.Error != "" {
		t.Fatalf("complete run %s: %s", runID, ack.Error)
	}
}

func (f *fixture) ack(t *testing.T, token string, message runnerv1.RunnerMessage) runnerv1.Ack {
	t.Helper()
	response := f.mustExchange(t, token, stepsHello, message)
	if len(response.Messages) != 1 || response.Messages[0].Ack == nil {
		t.Fatalf("answers = %+v, want one ack", response.Messages)
	}
	return *response.Messages[0].Ack
}

// refreshToken asks for a new forge token for a run, as the runner with token.
func (f *fixture) refreshToken(t *testing.T, token, runID string) (string, error) {
	t.Helper()
	client := connect.NewClient[runnerv1.RefreshTokenRequest, runnerv1.RefreshedToken](http.DefaultClient, f.http.URL+"/api"+runnerv1.RefreshTokenProcedure, connect.WithCodec(runnerv1.Codec{}))
	request := connect.NewRequest(&runnerv1.RefreshTokenRequest{RunID: runID})
	request.Header().Set("Authorization", "Bearer "+token)
	response, err := client.CallUnary(t.Context(), request)
	if err != nil {
		return "", err
	}
	return response.Msg.Token, nil
}

func assertJobState(t *testing.T, f *fixture, run runnerv1.RunRequest, want string) {
	t.Helper()
	job, err := f.store.Job(t.Context(), run.JobID)
	if err != nil || job.State != jobs.State(want) {
		t.Fatalf("job = %+v, err = %v", job, err)
	}
}

func TestARunnerIsGivenNoRunWhenNoneIsQueued(t *testing.T) {
	f := newFixture(t)
	if run := f.nextRun(t, f.token, stepsHello); run != nil {
		t.Fatalf("run = %+v", run)
	}
}

func TestAHelloRecordsTheRunnerAndItsRunIsNamedAfterItsToken(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	stored, err := f.runs.Get(t.Context(), run.RunID)
	if err != nil || stored.Runner != "runner-1" {
		t.Fatalf("run = %+v, err = %v", stored, err)
	}
	fleet := f.listRunners(t, f.token)
	if len(fleet.Runners) != 1 || fleet.Runners[0].Name != "runner-1" || !slices.Equal(fleet.Runners[0].Harnesses, []string{"steps"}) {
		t.Fatalf("runners = %v", fleet.Runners)
	}
}

// nextRunFor asks for a run with a hello written as JSON, as a runner that is
// not Jidoka's might write it, and returns the run it is given.
func (f *fixture) nextRunFor(t *testing.T, token, hello string) *runnerv1.RunRequest {
	t.Helper()
	body := `{"hello":` + hello + `,"messages":[{"ready":{}}]}`
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.http.URL+exchangePath, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var answer runnerv1.ExchangeResponse
	if err := json.NewDecoder(response.Body).Decode(&answer); err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("exchange with hello %s: status %d, %v", hello, response.StatusCode, err)
	}
	for _, message := range answer.Messages {
		if message.Run != nil {
			return message.Run
		}
	}
	return nil
}

// A runner that does not say how it isolates a run, or names a level this
// control plane does not know, is taken to isolate nothing: it gets only jobs
// whose pipeline needs no isolation.
func TestARunnerThatDoesNotSayItsIsolationGetsOnlyJobsThatNeedNone(t *testing.T) {
	f := newFixture(t)
	f.server.factory = &factory.Factory{Pipelines: map[string]factory.Pipeline{
		"sealed":  {Name: "sealed", Isolation: runnerv1.IsolationProcess, Steps: []runnerv1.Step{{Name: "work", Run: "echo hi"}}},
		"default": {Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "echo hi"}}},
	}}
	f.server.engine.Factory = f.server.factory
	var ids []string
	for _, pipeline := range []string{"sealed", "default"} {
		job, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "api", Repo: "owner/repo", Title: pipeline, Body: "Do it", Agent: pipeline, CreatedBy: "alice", SourceKey: pipeline})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, job.ID)
	}
	advance(t, f.server.engine, ids...)

	if run := f.nextRunFor(t, f.token, `{"harnesses":["steps"]}`); run == nil || run.Pipeline != "default" {
		t.Fatalf("a runner that does not say its isolation got %+v, want the default pipeline's run", run)
	}
	if run := f.nextRunFor(t, f.token, `{"harnesses":["steps"],"isolation":"titanium"}`); run != nil {
		t.Fatalf("a runner with an unknown isolation got %+v, want nothing", run)
	}
	if run := f.nextRunFor(t, f.newRunnerToken(t, "sandboxed"), `{"harnesses":["steps"],"isolation":"process"}`); run == nil || run.Pipeline != "sealed" {
		t.Fatalf("a runner with process isolation got %+v, want the sealed pipeline's run", run)
	}
}

func TestARunCarriesNoSecrets(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	body, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), f.token) || strings.Contains(strings.ToLower(string(body)), "gh_token") {
		t.Fatalf("run carries a secret: %s", body)
	}
}

func TestAHeartbeatEventsAndACompletionCarryARunToItsEnd(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	if f.heartbeat(t, f.token, run.RunID) {
		t.Fatal("the heartbeat of a running run was answered with a cancel")
	}
	event, _ := json.Marshal(runnerv1.RunEvent{Sequence: 1, Type: "agent.message"})
	if ack := f.sendEvents(t, f.token, run.RunID, event); ack != (runnerv1.Ack{RunID: run.RunID, Of: runnerv1.AckEvents, Cursor: 1}) {
		t.Fatalf("events ack = %+v", ack)
	}
	completion := runnerv1.Completion{State: string(runs.Succeeded), Report: &runnerv1.Report{Outcome: "no_change", Summary: "Done"}}
	if ack := f.complete(t, f.token, run.RunID, completion); ack != (runnerv1.Ack{RunID: run.RunID, Of: runnerv1.AckCompletion}) {
		t.Fatalf("completion ack = %+v", ack)
	}
	assertJobState(t, f, run, string(jobs.Done))

	// The run has ended: its runner is told to stop it, and nothing more is
	// recorded on it, however often the runner sends it.
	if !f.heartbeat(t, f.token, run.RunID) {
		t.Fatal("the heartbeat of an ended run was not answered with a cancel")
	}
	for name, ack := range map[string]runnerv1.Ack{
		"completion": f.complete(t, f.token, run.RunID, completion),
		"events":     f.sendEvents(t, f.token, run.RunID, event),
	} {
		if ack.Error == "" || ack.Retry {
			t.Fatalf("%s after the end = %+v, want it refused for good", name, ack)
		}
	}
}

func TestARunnerMessageThatCannotSucceedIsRefusedForGood(t *testing.T) {
	f := newFixture(t)
	if !f.heartbeat(t, f.token, "run_missing") {
		t.Fatal("the heartbeat of an unknown run was not answered with a cancel")
	}
	run := f.queueRun(t)
	if ack := f.complete(t, f.token, run.RunID, runnerv1.Completion{State: "exploded"}); ack.Error == "" || ack.Retry {
		t.Fatalf("a completion in an unknown state = %+v", ack)
	}
	gap, _ := json.Marshal(runnerv1.RunEvent{Sequence: 9, Type: "x"})
	if ack := f.sendEvents(t, f.token, run.RunID, gap); ack.Error == "" || ack.Retry {
		t.Fatalf("events after a gap = %+v", ack)
	}
	huge := json.RawMessage(`{"sequence":1,"type":"x","data":"` + strings.Repeat("a", runnerv1.MaxRunEventBatchBytes) + `"}`)
	if ack := f.sendEvents(t, f.token, run.RunID, huge); ack.Error == "" || ack.Retry {
		t.Fatalf("events larger than a batch may be = %+v", ack)
	}
	if response := f.call(t, http.MethodPost, exchangePath, f.token, map[string]any{"messages": []any{map[string]any{"completion": "not an object"}}}); response.Code != http.StatusBadRequest {
		t.Fatalf("a malformed message = %d: %s", response.Code, response.Body)
	}
	for _, message := range []runnerv1.RunnerMessage{{}, {Hello: &stepsHello}, {Ready: &runnerv1.Ready{}, Heartbeat: &runnerv1.Heartbeat{RunID: run.RunID}}} {
		if _, err := f.exchange(t, f.token, stepsHello, message); codeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("message %+v: err = %v", message, err)
		}
	}
}

func TestAHeartbeatOfACancelledRunIsAnsweredWithACancel(t *testing.T) {
	f := newFixture(t)
	run := f.queueRun(t)
	if _, err := f.store.Cancel(t.Context(), run.JobID, "alice"); err != nil {
		t.Fatal(err)
	}
	if !f.heartbeat(t, f.token, run.RunID) {
		t.Fatal("the heartbeat of a cancelled run was not answered with a cancel")
	}
}

// A runner that is ready for a run and finds none waits in its exchange, and
// is answered as soon as one is queued, not when it would ask again.
func TestAnExchangeWaitsForARunAndAnswersOnceOneIsQueued(t *testing.T) {
	f := newFixture(t)
	answered := make(chan runnerv1.ExchangeResponse, 1)
	go func() {
		response, err := exchangeAt(t.Context(), f.http.URL, f.token, runnerv1.ExchangeRequest{
			Hello:      stepsHello,
			Messages:   []runnerv1.RunnerMessage{{Ready: &runnerv1.Ready{}}},
			WaitMillis: runnerv1.MaxExchangeWait.Milliseconds(),
		})
		if err != nil {
			t.Error(err)
		}
		answered <- response
	}()
	select {
	case response := <-answered:
		t.Fatalf("answered before a run was queued: %+v", response)
	case <-time.After(200 * time.Millisecond):
	}
	job, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "api", Repo: "owner/repo", Title: "T", Body: "Do it", Agent: "default", CreatedBy: "alice", SourceKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	queued := time.Now()
	advance(t, f.server.engine, job.ID)
	select {
	case response := <-answered:
		if len(response.Messages) != 1 || response.Messages[0].Run == nil || response.Messages[0].Run.JobID != job.ID {
			t.Fatalf("answers = %+v", response.Messages)
		}
		if waited := time.Since(queued); waited >= f.server.runnerBackstop {
			t.Fatalf("answered %v after the run was queued, so the queue did not wake the exchange", waited)
		}
	case <-time.After(runnerv1.MaxExchangeWait):
		t.Fatal("the exchange was not answered")
	}
}

func TestAnExchangeWaitsNoLongerThanItAskedTo(t *testing.T) {
	f := newFixture(t)
	start := time.Now()
	response, err := exchangeAt(t.Context(), f.http.URL, f.token, runnerv1.ExchangeRequest{
		Hello:      stepsHello,
		Messages:   []runnerv1.RunnerMessage{{Ready: &runnerv1.Ready{}}},
		WaitMillis: 50,
	})
	if err != nil || len(response.Messages) != 0 {
		t.Fatalf("response = %+v, err = %v", response, err)
	}
	if waited := time.Since(start); waited < 50*time.Millisecond || waited > 5*time.Second {
		t.Fatalf("waited %v, want about 50ms", waited)
	}
}

// newRunnerToken makes a runner token for another machine named name.
func (f *fixture) newRunnerToken(t *testing.T, name string) string {
	t.Helper()
	token, err := f.identity.CreateToken(t.Context(), name, identity.RoleRunner)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// A runner token claims no more labels or isolation than its first hello, so
// a stolen one cannot take the runs meant for other runners.
func TestARunnerIsRefusedWhenItClaimsMoreThanItsFirstHello(t *testing.T) {
	f := newFixture(t)
	token := f.newRunnerToken(t, "laptop")
	first := runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}, Labels: []string{"linux"}}
	if _, err := f.exchange(t, token, first); err != nil {
		t.Fatal(err)
	}
	more := first
	more.Labels = []string{"deploy", "linux"}
	_, err := f.exchange(t, token, more)
	if codeOf(err) != connect.CodePermissionDenied || !strings.Contains(err.Error(), `label "deploy"`) || !strings.Contains(err.Error(), "Runners page") {
		t.Fatalf("err = %v", err)
	}
}
