package controlplane

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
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
	// A completion can take the control plane a while, so each message is
	// answered on its own and the stream goes on meanwhile, up to
	// maxAnswering at once.
	var answering sync.WaitGroup
	defer answering.Wait()
	answers := make(chan struct{}, maxAnswering)
	readies := 0
	assign := func() error {
		for readies > 0 {
			run, err := session.assign(ctx)
			if err != nil {
				fmt.Fprintf(s.log, "jidoka: could not give runner %s a run: %v\n", caller.name, err)
				return nil
			}
			if run == nil {
				return nil
			}
			if err := out.send(runnerv1.ControlMessage{Run: run}); err != nil {
				return err
			}
			readies--
		}
		return nil
	}
	backstop := time.NewTicker(s.runnerBackstop)
	defer backstop.Stop()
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
		case message := <-received:
			if err := checkMessage(message); err != nil {
				return err
			}
			switch {
			case message.Hello != nil:
				return connect.NewError(connect.CodeInvalidArgument, errors.New("a stream has one hello, its first message"))
			case message.Ready != nil:
				readies++
				if err := assign(); err != nil {
					return err
				}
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
		case <-w.wake:
			jobIDs := changedJobs(w.take())
			if len(jobIDs) == 0 {
				continue
			}
			if err := assign(); err != nil {
				return err
			}
			for _, runID := range session.stopped(ctx, jobIDs) {
				if err := out.send(runnerv1.ControlMessage{Cancel: &runnerv1.Cancel{RunID: runID}}); err != nil {
					return err
				}
			}
		case <-backstop.C:
			if err := s.stillRunner(ctx, caller.token); err != nil {
				return err
			}
			// Each look records the runner again, so a runner whose stream is
			// open stays online, and comes back if it was removed meanwhile.
			if err := s.fleet.RecordRunner(ctx, caller.name, session.hello); err != nil {
				fmt.Fprintf(s.log, "jidoka: could not record runner %s: %v\n", caller.name, err)
			}
			if err := assign(); err != nil {
				return err
			}
		}
	}
}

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
