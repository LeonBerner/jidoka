package controlplane

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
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

func (f *fixture) newRunnerToken(t *testing.T, name string) string {
	t.Helper()
	token, err := f.identity.CreateToken(t.Context(), name, identity.RoleRunner)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

type testStream struct {
	t        *testing.T
	stream   *connect.BidiStreamForClient[runnerv1.RunnerMessage, runnerv1.ControlMessage]
	received chan runnerv1.ControlMessage
	ended    chan error
}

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
	// A cancelled context does not end a stream whose request is still open.
	// Closing both sides does.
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
