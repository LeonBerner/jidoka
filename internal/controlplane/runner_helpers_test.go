package controlplane

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const exchangePath = "/api" + runnerv1.ExchangeProcedure

var stepsHello = runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}}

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

func (f *fixture) nextRun(t *testing.T, token string, hello runnerv1.Hello) *runnerv1.RunRequest {
	t.Helper()
	for _, answer := range f.mustExchange(t, token, hello, runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}}).Messages {
		if answer.Run != nil {
			return answer.Run
		}
	}
	return nil
}

func (f *fixture) mustNextRun(t *testing.T, token string, hello runnerv1.Hello) runnerv1.RunRequest {
	t.Helper()
	run := f.nextRun(t, token, hello)
	if run == nil {
		t.Fatal("the runner was given no run")
	}
	return *run
}

func (f *fixture) heartbeat(t *testing.T, token, runID string) bool {
	t.Helper()
	for _, answer := range f.mustExchange(t, token, stepsHello, runnerv1.RunnerMessage{Heartbeat: &runnerv1.Heartbeat{RunID: runID}}).Messages {
		if answer.Cancel != nil && answer.Cancel.RunID == runID {
			return true
		}
	}
	return false
}

func (f *fixture) sendEvents(t *testing.T, token, runID string, events ...json.RawMessage) runnerv1.Ack {
	t.Helper()
	return f.ack(t, token, runnerv1.RunnerMessage{Events: &runnerv1.Events{RunID: runID, Events: events}})
}

func (f *fixture) complete(t *testing.T, token, runID string, completion runnerv1.Completion) runnerv1.Ack {
	t.Helper()
	completion.RunID = runID
	return f.ack(t, token, runnerv1.RunnerMessage{Completion: &completion})
}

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
