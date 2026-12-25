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

const maxAnswering = 16

func (p *runnerProtocol) connectRunner(ctx context.Context, stream *connect.BidiStream[runnerv1.RunnerMessage, runnerv1.ControlMessage]) error {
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
	session, err := p.openRunnerSession(ctx, caller.name, *first.Hello)
	if err != nil {
		return err
	}
	// Watch before the first look for a run, so that a run queued meanwhile
	// wakes the loop.
	w, unwatch := p.feed.watch("")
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
	// Runs are handed out apart from the runner's messages, so a burst of changes
	// does not keep the runner's events waiting.
	runs := &runHandout{protocol: p, session: session, out: out, token: caller.token, kind: runnerKind(session.hello), readies: make(chan struct{}, 1), nudges: make(chan struct{}, 1), quit: make(chan struct{})}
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
	// Answer each message on its own, because a completion can take a while
	// and the stream must go on reading.
	var answering sync.WaitGroup
	defer answering.Wait()
	answers := make(chan struct{}, maxAnswering)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-p.feed.closed:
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

type runHandout struct {
	protocol *runnerProtocol
	session  *runnerSession
	out      *runnerStream
	token    string
	kind     string
	waiting  atomic.Int64
	readies  chan struct{}
	nudges   chan struct{}
	quit     chan struct{}
}

func (h *runHandout) nudge() {
	select {
	case h.nudges <- struct{}{}:
	default:
	}
}

func (h *runHandout) lookOnChange(ctx context.Context) error {
	if h.waiting.Load() <= 0 || !h.protocol.lookers.enter(h) {
		return nil
	}
	err := h.assign(ctx)
	h.protocol.lookers.leave(h, h.waiting.Load() <= 0)
	return err
}

func (h *runHandout) ready() {
	h.waiting.Add(1)
	select {
	case h.readies <- struct{}{}:
	default: // A signal is already waiting, and the look it starts sees this Ready too.
	}
}

func (h *runHandout) serve(ctx context.Context, w *watcher) error {
	p, name := h.protocol, h.session.name
	backstop := time.NewTicker(p.backstop)
	defer backstop.Stop()
	defer p.lookers.forget(h)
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
			// Only a change goes through the lookers. A Ready and the backstop
			// always look, because a retry's backoff can end with no change.
			if err := h.lookOnChange(ctx); err != nil {
				return err
			}
			for _, runID := range h.session.stopped(ctx, jobIDs) {
				if err := h.out.send(runnerv1.ControlMessage{Cancel: &runnerv1.Cancel{RunID: runID}}); err != nil {
					return err
				}
			}
		case <-backstop.C:
			if err := p.stillRunner(ctx, h.token); err != nil {
				return err
			}
			// Each look records the runner again, so a runner whose stream is
			// open stays online, and comes back if it was removed meanwhile.
			if err := p.fleet.RecordRunner(ctx, name, h.session.hello); err != nil {
				fmt.Fprintf(p.log, "jidoka: could not record runner %s: %v\n", name, err)
			}
			if err := h.assign(ctx); err != nil {
				return err
			}
		}
	}
}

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
			fmt.Fprintf(h.protocol.log, "jidoka: could not give runner %s a run: %v\n", h.session.name, err)
			return nil
		}
		if given == 0 {
			return nil
		}
	}
	return nil
}

// maxClaimed stays small, because the claimed jobs stay locked until the claim
// commits, and the stream can send none of its runs before then.
const maxClaimed = 8

// A failure to check is no refusal, and the next look checks again.
func (p *runnerProtocol) stillRunner(ctx context.Context, token string) error {
	_, status, err := p.authenticateRunner(ctx, token)
	switch {
	case err == nil, status >= http.StatusInternalServerError:
		return nil
	case status == http.StatusUnauthorized:
		return connect.NewError(connect.CodeUnauthenticated, err)
	}
	return connect.NewError(connect.CodePermissionDenied, err)
}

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
