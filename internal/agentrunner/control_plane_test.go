package agentrunner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// fakeControlPlane serves the runner protocol from memory. It gives out the
// runs queued on it, answers heartbeats, takes events and records
// completions. A test changes how it answers with the hooks.
type fakeControlPlane struct {
	mu          sync.Mutex
	queue       []runnerv1.RunRequest
	hello       runnerv1.Hello
	token       string
	readies     int
	heartbeats  map[string]int
	completions map[string]runnerv1.Completion
	// done receives the ID of each run whose completion it records.
	done chan string

	// rejecting refuses every call as from a token it does not know.
	rejecting bool
	// heartbeat answers a heartbeat: whether to cancel the run, or an error
	// that fails the call.
	heartbeat func(runID string) (bool, error)
	// events sees each batch of events before it is acknowledged.
	events func(runnerv1.Events)
	// complete answers a completion. It records one by calling record.
	complete func(ctx context.Context, completion runnerv1.Completion) runnerv1.Ack
}

func newFakeControlPlane(queue ...string) *fakeControlPlane {
	plane := &fakeControlPlane{heartbeats: map[string]int{}, completions: map[string]runnerv1.Completion{}, done: make(chan string, 16)}
	for _, id := range queue {
		plane.queue = append(plane.queue, runnerv1.RunRequest{RunID: id, Pipeline: "default"})
	}
	plane.heartbeat = func(string) (bool, error) { return false, nil }
	plane.complete = func(_ context.Context, completion runnerv1.Completion) runnerv1.Ack { return plane.record(completion) }
	return plane
}

// Handler serves the runner protocol under /api, as the control plane does.
func (p *fakeControlPlane) Handler() http.Handler {
	mux := http.NewServeMux()
	options := connect.WithCodec(runnerv1.Codec{})
	mux.Handle("/api"+runnerv1.ExchangeProcedure, http.StripPrefix("/api", connect.NewUnaryHandler(runnerv1.ExchangeProcedure, p.exchange, options)))
	mux.Handle("/api"+runnerv1.RefreshTokenProcedure, http.StripPrefix("/api", connect.NewUnaryHandler(runnerv1.RefreshTokenProcedure, p.refreshToken, options)))
	return mux
}

// record stores a completion and acknowledges it.
func (p *fakeControlPlane) record(completion runnerv1.Completion) runnerv1.Ack {
	p.mu.Lock()
	p.completions[completion.RunID] = completion
	p.mu.Unlock()
	p.done <- completion.RunID
	return runnerv1.Ack{RunID: completion.RunID, Of: runnerv1.AckCompletion}
}

func (p *fakeControlPlane) completion(id string) runnerv1.Completion {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.completions[id]
}

func (p *fakeControlPlane) push(runs ...runnerv1.RunRequest) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.queue = append(p.queue, runs...)
}

func (p *fakeControlPlane) seen() (runnerv1.Hello, string, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.hello, p.token, p.readies
}

func (p *fakeControlPlane) heartbeatsOf(runID string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.heartbeats[runID]
}

// greet notes who called, and refuses the call while the plane rejects tokens.
func (p *fakeControlPlane) greet(header http.Header, hello *runnerv1.Hello) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.token = header.Get("Authorization")
	if hello != nil {
		p.hello = *hello
	}
	if p.rejecting {
		return connect.NewError(connect.CodeUnauthenticated, errors.New("invalid token"))
	}
	return nil
}

func (p *fakeControlPlane) reject(rejecting bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rejecting = rejecting
}

// take gives out the oldest queued run, or nil.
func (p *fakeControlPlane) take() *runnerv1.RunRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.queue) == 0 {
		return nil
	}
	run := p.queue[0]
	p.queue = p.queue[1:]
	return &run
}

// answer handles a heartbeat, events or a completion.
func (p *fakeControlPlane) answer(ctx context.Context, message runnerv1.RunnerMessage) (*runnerv1.ControlMessage, error) {
	switch {
	case message.Heartbeat != nil:
		runID := message.Heartbeat.RunID
		p.mu.Lock()
		p.heartbeats[runID]++
		p.mu.Unlock()
		cancel, err := p.heartbeat(runID)
		if err != nil || !cancel {
			return nil, err
		}
		return &runnerv1.ControlMessage{Cancel: &runnerv1.Cancel{RunID: runID}}, nil
	case message.Events != nil:
		if p.events != nil {
			p.events(*message.Events)
		}
		var last runnerv1.RunEvent
		if events := message.Events.Events; len(events) > 0 {
			_ = json.Unmarshal(events[len(events)-1], &last)
		}
		return &runnerv1.ControlMessage{Ack: &runnerv1.Ack{RunID: message.Events.RunID, Of: runnerv1.AckEvents, Cursor: last.Sequence}}, nil
	case message.Completion != nil:
		ack := p.complete(ctx, *message.Completion)
		return &runnerv1.ControlMessage{Ack: &ack}, nil
	}
	return nil, nil
}

func (p *fakeControlPlane) exchange(ctx context.Context, request *connect.Request[runnerv1.ExchangeRequest]) (*connect.Response[runnerv1.ExchangeResponse], error) {
	if err := p.greet(request.Header(), &request.Msg.Hello); err != nil {
		return nil, err
	}
	var answers []runnerv1.ControlMessage
	for _, message := range request.Msg.Messages {
		if message.Ready != nil {
			p.mu.Lock()
			p.readies++
			p.mu.Unlock()
			if run := p.wait(ctx, time.Duration(request.Msg.WaitMillis)*time.Millisecond); run != nil {
				answers = append(answers, runnerv1.ControlMessage{Run: run})
			}
			continue
		}
		answer, err := p.answer(ctx, message)
		if err != nil {
			return nil, err
		}
		if answer != nil {
			answers = append(answers, *answer)
		}
	}
	return connect.NewResponse(&runnerv1.ExchangeResponse{Messages: answers}), nil
}

// wait gives out a run as soon as one is queued, for up to wait.
func (p *fakeControlPlane) wait(ctx context.Context, wait time.Duration) *runnerv1.RunRequest {
	deadline := time.Now().Add(wait)
	for {
		if run := p.take(); run != nil {
			return run
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			return nil
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (p *fakeControlPlane) refreshToken(_ context.Context, request *connect.Request[runnerv1.RefreshTokenRequest]) (*connect.Response[runnerv1.RefreshedToken], error) {
	if err := p.greet(request.Header(), nil); err != nil {
		return nil, err
	}
	return connect.NewResponse(&runnerv1.RefreshedToken{Token: "fresh-for-" + request.Msg.RunID}), nil
}

// protocolRequest reports whether r calls the runner protocol.
func protocolRequest(r *http.Request) bool {
	return strings.HasPrefix(r.URL.Path, "/api"+runnerv1.ServicePath)
}
