package controlplane

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// maxAnswering is how many of a runner's messages its stream answers at once.
// A run has at most one batch of events and one completion unanswered, so this
// holds back only a runner with more than eight runs reporting at the same
// moment, and only until an answer is sent.
const maxAnswering = 16

// connectRunner serves a runner's stream. It opens with the runner's hello
// and the control plane's welcome. From then on, each Ready is answered with
// a run as soon as one is queued that the runner can take, a heartbeat, events
// or a completion as an exchange answers them, and a run the runner holds is
// stopped with a Cancel as soon as its job changes so that it should stop.
func (s *Server) connectRunner(ctx context.Context, stream *connect.BidiStream[runnerv1.RunnerMessage, runnerv1.ControlMessage]) error {
	caller := runnerFrom(ctx)
	first, err := stream.Receive()
	if err != nil {
		return err
	}
	if err := checkMessage(*first); err != nil {
		return err
	}
	if first.Hello == nil {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("a stream starts with a hello"))
	}
	session, err := s.openRunnerSession(ctx, caller.name, *first.Hello)
	if err != nil {
		return err
	}
	// Watch before the first look for a run, so that a run queued meanwhile
	// wakes the loop.
	w, unwatch := s.feed.watch("")
	defer unwatch()
	out := &runnerStream{ctx: ctx, stream: stream}
	if err := out.send(runnerv1.ControlMessage{Welcome: &runnerv1.Welcome{}}); err != nil {
		return err
	}
	received := make(chan runnerv1.RunnerMessage)
	ended := make(chan error, 1)
	go func() {
		for {
			message, err := stream.Receive()
			if err != nil {
				ended <- err
				return
			}
			select {
			case received <- *message:
			case <-ctx.Done():
				return
			}
		}
	}()
	// Runs are handed out apart from the runner's messages. Each change to any
	// job is a reason to look for a run, so under a burst of them the looks
	// follow one another without a break, and the runner's events would wait.
	runs := &runHandout{server: s, session: session, out: out, token: caller.token, kind: runnerKind(session.hello), readies: make(chan struct{}, 1), nudges: make(chan struct{}, 1), quit: make(chan struct{})}
	handedOut := make(chan error, 1)
	go func() { handedOut <- runs.serve(ctx, w) }()
	// The handler must outlive every send on its stream. Closing quit lets a
	// claim under way finish, so its run is still sent.
	defer func() {
		close(runs.quit)
		if handedOut != nil {
			<-handedOut
		}
	}()
	// A completion can take the control plane a while, so each message is
	// answered on its own and the stream goes on meanwhile, up to
	// maxAnswering at once.
	var answering sync.WaitGroup
	defer answering.Wait()
	answers := make(chan struct{}, maxAnswering)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.feed.closed:
			return connect.NewError(connect.CodeUnavailable, errors.New("jidoka is shutting down"))
		case err := <-ended:
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		case err := <-handedOut:
			handedOut = nil
			return err
		case message := <-received:
			if err := checkMessage(message); err != nil {
				return err
			}
			switch {
			case message.Hello != nil:
				return connect.NewError(connect.CodeInvalidArgument, errors.New("a stream has one hello, its first message"))
			case message.Ready != nil:
				runs.ready()
			default:
				select {
				case answers <- struct{}{}:
				case <-ctx.Done():
					return ctx.Err()
				}
				answering.Go(func() {
					defer func() { <-answers }()
					if answer := session.answer(ctx, message); answer != nil {
						_ = out.send(*answer)
					}
				})
			}
		}
	}
}

// runHandout sends a runner's stream a run for each Ready, and a Cancel for
// each run it should stop.
type runHandout struct {
	server  *Server
	session *runnerSession
	out     *runnerStream
	token   string
	// kind is the session's runnerKind.
	kind string
	// waiting is how many Readies have no run yet. readies holds a signal once
	// there is a new one.
	waiting atomic.Int64
	readies chan struct{}
	// nudges holds a signal once a stream that looked asks this one to look in
	// its place (lookers.go).
	nudges chan struct{}
	quit   chan struct{}
}

// nudge never blocks.
func (h *runHandout) nudge() {
	select {
	case h.nudges <- struct{}{}:
	default:
	}
}

// lookOnChange looks for runs unless maxLookers of the runner's kind already
// do.
func (h *runHandout) lookOnChange(ctx context.Context) error {
	if h.waiting.Load() <= 0 || !h.server.lookers.enter(h) {
		return nil
	}
	err := h.assign(ctx)
	h.server.lookers.leave(h, h.waiting.Load() <= 0)
	return err
}

// ready never blocks, so the stream goes on reading the runner's messages.
func (h *runHandout) ready() {
	h.waiting.Add(1)
	select {
	case h.readies <- struct{}{}:
	default: // A signal is already waiting, and the look it starts sees this Ready too.
	}
}

// serve returns nil once quit closes, and an error when the stream must end.
func (h *runHandout) serve(ctx context.Context, w *watcher) error {
	s, name := h.server, h.session.name
	backstop := time.NewTicker(s.runnerBackstop)
	defer backstop.Stop()
	defer s.lookers.forget(h)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-h.quit:
			return nil
		case <-h.readies:
			if err := h.assign(ctx); err != nil {
				return err
			}
		case <-h.nudges:
			if err := h.lookOnChange(ctx); err != nil {
				return err
			}
		case <-w.wake:
			jobIDs := changedJobs(w.take())
			if len(jobIDs) == 0 {
				continue
			}
			// A Ready and the backstop always look: a run can also become one the
			// runner may take with no change, as a retry's backoff ends.
			if err := h.lookOnChange(ctx); err != nil {
				return err
			}
			for _, runID := range h.session.stopped(ctx, jobIDs) {
				if err := h.out.send(runnerv1.ControlMessage{Cancel: &runnerv1.Cancel{RunID: runID}}); err != nil {
					return err
				}
			}
		case <-backstop.C:
			if err := s.stillRunner(ctx, h.token); err != nil {
				return err
			}
			// Each look records the runner again, so a runner whose stream is
			// open stays online, and comes back if it was removed meanwhile.
			if err := s.fleet.RecordRunner(ctx, name, h.session.hello); err != nil {
				fmt.Fprintf(s.log, "jidoka: could not record runner %s: %v\n", name, err)
			}
			if err := h.assign(ctx); err != nil {
				return err
			}
		}
	}
}

// assign sends runs until each Ready has one or no queued run is left that the
// runner can take, claiming as many at once as Readies wait. It claims none
// once quit closes.
func (h *runHandout) assign(ctx context.Context) error {
	for h.waiting.Load() > 0 {
		select {
		case <-h.quit:
			return nil
		default:
		}
		// AssignMany gives runs one at a time, so sent needs no lock.
		var sent error
		given, err := h.session.assignMany(ctx, int(min(h.waiting.Load(), maxClaimed)), func(run *runnerv1.RunRequest) {
			if sent == nil {
				if sent = h.out.send(runnerv1.ControlMessage{Run: run}); sent == nil {
					h.waiting.Add(-1)
				}
			}
		})
		if sent != nil {
			return sent
		}
		if err != nil {
			fmt.Fprintf(h.server.log, "jidoka: could not give runner %s a run: %v\n", h.session.name, err)
			return nil
		}
		if given == 0 {
			return nil
		}
	}
	return nil
}

// maxClaimed is the most runs a stream claims in one transaction. Their jobs
// stay locked, and none of them can be sent, until it commits, so a runner
// with many free slots fills them in a few short claims rather than one long one.
const maxClaimed = 8

// stillRunner checks again the token a stream was opened with, so a stream
// ends once its token is revoked or replaced. A failure to check is no
// refusal, and the next look checks again.
func (s *Server) stillRunner(ctx context.Context, token string) error {
	_, status, err := s.authenticateRunner(ctx, token)
	switch {
	case err == nil, status >= http.StatusInternalServerError:
		return nil
	case status == http.StatusUnauthorized:
		return connect.NewError(connect.CodeUnauthenticated, err)
	}
	return connect.NewError(connect.CodePermissionDenied, err)
}

// runnerStream sends to a runner's stream one message at a time.
type runnerStream struct {
	ctx    context.Context
	stream *connect.BidiStream[runnerv1.RunnerMessage, runnerv1.ControlMessage]
	mu     sync.Mutex
}

func (o *runnerStream) send(message runnerv1.ControlMessage) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return send(o.ctx, o.stream, &message)
}
