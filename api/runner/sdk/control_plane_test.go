package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// fakeControlPlane serves the runner protocol from memory, over a stream and
// by long poll. It gives out the runs queued on it, answers heartbeats, takes
// events and records completions. A test changes how it answers with the
// hooks.
type fakeControlPlane struct {
	mu          sync.Mutex
	queue       []runnerv1.RunRequest
	heartbeats  map[string]int
	completions map[string]runnerv1.Completion
	// done receives the ID of each run whose completion it records.
	done chan string
	// streams counts the streams it welcomed, and live holds the drop of each
	// stream and waiting exchange still open.
	streams int
	live    map[any]context.CancelFunc
	// calls counts the streams the runner opened and the exchanges it sent,
	// and readies the readies it sent on either.
	calls   int
	readies int

	// rejecting refuses every call as from a token it does not know.
	rejecting bool
	// down refuses every call as a control plane out of reach does.
	down bool
	// refusingStreams refuses every stream as a proxy that holds none would.
	refusingStreams bool
	// heartbeat answers a heartbeat: whether to cancel the run, or an error
	// that fails the call.
	heartbeat func(runID string) (bool, error)
	// complete answers a completion. It records one by calling record.
	complete func(ctx context.Context, completion runnerv1.Completion) runnerv1.Ack
}

func newFakeControlPlane(queue ...string) *fakeControlPlane {
	plane := &fakeControlPlane{heartbeats: map[string]int{}, completions: map[string]runnerv1.Completion{}, done: make(chan string, 16), live: map[any]context.CancelFunc{}}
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
	mux.Handle("/api"+runnerv1.ConnectProcedure, http.StripPrefix("/api", connect.NewBidiStreamHandler(runnerv1.ConnectProcedure, p.connect, options)))
	mux.Handle("/api"+runnerv1.ExchangeProcedure, http.StripPrefix("/api", connect.NewUnaryHandler(runnerv1.ExchangeProcedure, p.exchange, options)))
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

func (p *fakeControlPlane) heartbeatsOf(runID string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.heartbeats[runID]
}

// admit refuses a call while the plane rejects tokens or is down.
func (p *fakeControlPlane) admit() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.rejecting:
		return connect.NewError(connect.CodeUnauthenticated, errors.New("invalid token"))
	case p.down:
		return connect.NewError(connect.CodeUnavailable, errors.New("down"))
	}
	return nil
}

// goDown ends every open stream and waiting exchange and refuses every call
// until comeBack, as a control plane that restarts does.
func (p *fakeControlPlane) goDown() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = true
	for _, drop := range p.live {
		drop()
	}
}

func (p *fakeControlPlane) comeBack() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = false
}

func (p *fakeControlPlane) called() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
}

func (p *fakeControlPlane) readied() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.readies++
}

func (p *fakeControlPlane) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *fakeControlPlane) readyCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.readies
}

func (p *fakeControlPlane) reject(rejecting bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rejecting = rejecting
}

func (p *fakeControlPlane) refuseStreams(refusing bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.refusingStreams = refusing
}

func (p *fakeControlPlane) streamCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.streams
}

// drop ends every open stream and waiting exchange, as a control plane that
// restarts does.
func (p *fakeControlPlane) drop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, drop := range p.live {
		drop()
	}
}

// take gives out the oldest queued run while ctx lasts, or nil. A stream that
// ended takes no run that was queued after.
func (p *fakeControlPlane) take(ctx context.Context) *runnerv1.RunRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.queue) == 0 || ctx.Err() != nil {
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
	p.called()
	if err := p.admit(); err != nil {
		return nil, err
	}
	var answers []runnerv1.ControlMessage
	for _, message := range request.Msg.Messages {
		if message.Ready != nil {
			run, err := p.hold(ctx, request)
			if err != nil {
				return nil, err
			}
			if run != nil {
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

// hold counts the ready of an exchange and waits for a run to answer it, for
// as long as the exchange asks. goDown and drop end the wait, as a control
// plane that restarts ends every exchange it holds, and the exchange fails as
// one out of reach does.
func (p *fakeControlPlane) hold(ctx context.Context, request *connect.Request[runnerv1.ExchangeRequest]) (*runnerv1.RunRequest, error) {
	ctx, drop := context.WithCancel(ctx)
	defer drop()
	p.mu.Lock()
	p.live[request] = drop
	p.readies++
	p.mu.Unlock()
	run := p.wait(ctx, time.Duration(request.Msg.WaitMillis)*time.Millisecond)
	p.mu.Lock()
	delete(p.live, request)
	p.mu.Unlock()
	if ctx.Err() != nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("the exchange was dropped"))
	}
	return run, p.admit()
}

// wait gives out a run as soon as one is queued, for up to wait or until the
// plane refuses calls.
func (p *fakeControlPlane) wait(ctx context.Context, wait time.Duration) *runnerv1.RunRequest {
	deadline := time.Now().Add(wait)
	for {
		if run := p.take(ctx); run != nil {
			return run
		}
		if ctx.Err() != nil || time.Now().After(deadline) || p.admit() != nil {
			return nil
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// fakeStream is one stream the fake control plane holds open.
type fakeStream struct {
	mu     sync.Mutex
	stream *connect.BidiStream[runnerv1.RunnerMessage, runnerv1.ControlMessage]
}

func (s *fakeStream) send(message runnerv1.ControlMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stream.Send(&message)
}

// connect serves a stream: a welcome for the hello, a run for each Ready as
// soon as one is queued, and the answers to the rest. A heartbeat that fails
// ends the stream, as a control plane out of reach does.
func (p *fakeControlPlane) connect(ctx context.Context, bidi *connect.BidiStream[runnerv1.RunnerMessage, runnerv1.ControlMessage]) error {
	p.called()
	if _, err := bidi.Receive(); err != nil {
		return err
	}
	if err := p.admit(); err != nil {
		return err
	}
	ctx, drop := context.WithCancel(ctx)
	// Nothing sends once the handler returns: it leaves the live streams,
	// stops what it started and waits for it.
	var answering sync.WaitGroup
	defer answering.Wait()
	defer drop()
	stream := &fakeStream{stream: bidi}
	p.mu.Lock()
	if p.refusingStreams {
		p.mu.Unlock()
		return connect.NewError(connect.CodeUnavailable, errors.New("streams are refused"))
	}
	p.streams++
	p.live[stream] = drop
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.live, stream)
		p.mu.Unlock()
	}()
	if err := stream.send(runnerv1.ControlMessage{Welcome: &runnerv1.Welcome{}}); err != nil {
		return err
	}
	received := make(chan runnerv1.RunnerMessage)
	go func() {
		defer drop()
		for {
			message, err := bidi.Receive()
			if err != nil {
				return
			}
			select {
			case received <- *message:
			case <-ctx.Done():
				return
			}
		}
	}()
	failed := make(chan error, 1)
	for {
		select {
		case <-ctx.Done():
			return connect.NewError(connect.CodeUnavailable, errors.New("the stream was dropped"))
		case err := <-failed:
			return err
		case message := <-received:
			if message.Ready != nil {
				p.readied()
				answering.Go(func() {
					if run := p.wait(ctx, time.Hour); run != nil {
						_ = stream.send(runnerv1.ControlMessage{Run: run})
					}
				})
				continue
			}
			answering.Go(func() {
				answer, err := p.answer(ctx, message)
				if err != nil {
					select {
					case failed <- err:
					default:
					}
					return
				}
				if answer != nil {
					_ = stream.send(*answer)
				}
			})
		}
	}
}
