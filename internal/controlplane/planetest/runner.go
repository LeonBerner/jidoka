package planetest

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// ExchangePath is the long poll of the runner protocol.
const ExchangePath = "/api" + runnerv1.ExchangeProcedure

// StepsHello is the hello of a runner that runs steps and has no label.
var StepsHello = runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}}

// Runner speaks the runner protocol, and executes nothing.
type Runner struct {
	Name  string
	Token string
	Hello runnerv1.Hello
	url   string
}

// NewRunner registers a runner with a runner token of its own.
func (p *Plane) NewRunner(t testing.TB, name string) *Runner {
	t.Helper()
	created := Must(t, p.Operator.Tokens.CreateToken, &jidokav1.CreateTokenRequest{Name: name, Role: jidokav1.TokenRole_TOKEN_ROLE_RUNNER})
	return p.RunnerWith(name, created.Secret)
}

// RunnerWith speaks the runner protocol with any token, also one that the
// control plane refuses.
func (p *Plane) RunnerWith(name, token string) *Runner {
	return &Runner{Name: name, Token: token, Hello: StepsHello, url: p.URL}
}

func (r *Runner) exchange(ctx context.Context, wait time.Duration, messages []runnerv1.RunnerMessage) ([]runnerv1.ControlMessage, error) {
	client := connect.NewClient[runnerv1.ExchangeRequest, runnerv1.ExchangeResponse](http.DefaultClient, r.url+ExchangePath, connect.WithCodec(runnerv1.Codec{}))
	request := connect.NewRequest(&runnerv1.ExchangeRequest{Hello: r.Hello, Messages: messages, WaitMillis: wait.Milliseconds()})
	request.Header().Set("Authorization", "Bearer "+r.Token)
	response, err := client.CallUnary(ctx, request)
	if err != nil {
		return nil, err
	}
	return response.Msg.Messages, nil
}

func (r *Runner) Exchange(t testing.TB, messages ...runnerv1.RunnerMessage) ([]runnerv1.ControlMessage, error) {
	t.Helper()
	return r.exchange(t.Context(), 0, messages)
}

// Ask waits this long for a run, and returns nil when none came.
func (r *Runner) Ask(t testing.TB, wait time.Duration) *runnerv1.RunRequest {
	t.Helper()
	return r.poll(t, wait)
}

// Next waits for a run.
func (r *Runner) Next(t testing.TB) *runnerv1.RunRequest {
	t.Helper()
	run := r.poll(t, patience)
	if run == nil {
		t.Fatalf("runner %s got no run in %s", r.Name, patience)
	}
	return run
}

// Look asks once for a run, and returns nil when none is for this runner now.
// Wait with Plane.Queued first, because a job queues its run a moment after it
// starts.
func (r *Runner) Look(t testing.TB) *runnerv1.RunRequest {
	t.Helper()
	return r.poll(t, 0)
}

func (r *Runner) poll(t testing.TB, wait time.Duration) *runnerv1.RunRequest {
	t.Helper()
	answers, err := r.exchange(t.Context(), wait, []runnerv1.RunnerMessage{{Ready: &runnerv1.Ready{}}})
	if err != nil {
		t.Fatalf("runner %s asks for a run: %v", r.Name, err)
	}
	for _, answer := range answers {
		if answer.Run != nil {
			return answer.Run
		}
	}
	return nil
}

// Heartbeat reports whether the control plane answered that the run must stop.
func (r *Runner) Heartbeat(t testing.TB, runID string) bool {
	t.Helper()
	answers, err := r.Exchange(t, runnerv1.RunnerMessage{Heartbeat: &runnerv1.Heartbeat{RunID: runID}})
	if err != nil {
		t.Fatal(err)
	}
	for _, answer := range answers {
		if answer.Cancel != nil && answer.Cancel.RunID == runID {
			return true
		}
	}
	return false
}

func (r *Runner) SendEvents(t testing.TB, runID string, events ...json.RawMessage) runnerv1.Ack {
	t.Helper()
	return r.ack(t, runnerv1.RunnerMessage{Events: &runnerv1.Events{RunID: runID, Events: events}})
}

func (r *Runner) Report(t testing.TB, runID string, completion runnerv1.Completion) runnerv1.Ack {
	t.Helper()
	completion.RunID = runID
	return r.ack(t, runnerv1.RunnerMessage{Completion: &completion})
}

// Complete is Report for a completion that the control plane has to take.
func (r *Runner) Complete(t testing.TB, runID string, completion runnerv1.Completion) {
	t.Helper()
	if ack := r.Report(t, runID, completion); ack.Error != "" {
		t.Fatalf("complete run %s: %s", runID, ack.Error)
	}
}

func (r *Runner) ack(t testing.TB, message runnerv1.RunnerMessage) runnerv1.Ack {
	t.Helper()
	answers, err := r.Exchange(t, message)
	if err != nil {
		t.Fatal(err)
	}
	if len(answers) != 1 || answers[0].Ack == nil {
		t.Fatalf("answers = %+v, want one ack", answers)
	}
	return *answers[0].Ack
}

// RefreshToken asks for a new forge token for a run.
func (r *Runner) RefreshToken(t testing.TB, runID string) (string, error) {
	t.Helper()
	client := connect.NewClient[runnerv1.RefreshTokenRequest, runnerv1.RefreshedToken](http.DefaultClient, r.url+"/api"+runnerv1.RefreshTokenProcedure, connect.WithCodec(runnerv1.Codec{}))
	request := connect.NewRequest(&runnerv1.RefreshTokenRequest{RunID: runID})
	request.Header().Set("Authorization", "Bearer "+r.Token)
	response, err := client.CallUnary(t.Context(), request)
	if err != nil {
		return "", err
	}
	return response.Msg.Token, nil
}
