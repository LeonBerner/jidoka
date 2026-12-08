package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// welcomeTimeout bounds how long a new stream waits for the control plane to
// answer its hello.
const welcomeTimeout = 10 * time.Second

// stream is the link over one Connect stream to the control plane. A call
// that finds no stream open dials one, so a stream that broke is opened again
// by whatever needs it next. A slot that waits for a run sends its Ready on
// the stream it waits on, and again on the next if that one breaks.
type stream struct {
	client *client
	hello  runnerv1.Hello
	stop   func(runID string)
	log    io.Writer
	slots  int
	// lifetime outlives the daemon's context, so a stopping daemon can still
	// report its runs. Every session ends with it.
	lifetime context.Context
	shutdown context.CancelFunc

	// dialing holds one token, which a caller takes to read live or open a
	// session in its place.
	dialing chan struct{}
	live    *session
	// worked says a session has opened, so the control plane holds streams.
	worked atomic.Bool
}

func newStream(client *client, hello runnerv1.Hello, stop func(string), log io.Writer, slots int) *stream {
	lifetime, shutdown := context.WithCancel(context.Background())
	return &stream{client: client, hello: hello, stop: stop, log: log, slots: max(slots, 1), lifetime: lifetime, shutdown: shutdown, dialing: make(chan struct{}, 1)}
}

// session is one stream to the control plane, from its welcome to its end.
type session struct {
	bidi *connect.BidiStreamForClient[runnerv1.RunnerMessage, runnerv1.ControlMessage]
	// context ends with the session, and close ends it.
	context context.Context
	close   context.CancelFunc
	// runs holds the runs the control plane sent for this session's Readies.
	runs chan runnerv1.RunRequest
	// done closes when the session ends, and err then says why.
	done chan struct{}
	err  error

	sending sync.Mutex
	mu      sync.Mutex
	waiting map[ackKey]chan runnerv1.Ack
}

// ackKey names what an Ack answers. A run has at most one batch of events and
// one completion in flight.
type ackKey struct {
	runID string
	of    runnerv1.AckOf
}

// session returns the open session, or dials one.
func (s *stream) session(ctx context.Context) (*session, error) {
	select {
	case s.dialing <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-s.dialing }()
	if s.live != nil && !s.live.ended() {
		return s.live, nil
	}
	live, err := s.open(ctx)
	if err != nil {
		return nil, err
	}
	s.live = live
	s.worked.Store(true)
	fmt.Fprintf(s.log, "jidoka: connected to the control plane at %s over a stream\n", s.client.base)
	return live, nil
}

// open dials a stream, says hello and waits for the welcome, for at most
// welcomeTimeout and while ctx lasts. The session it opens outlives both.
func (s *stream) open(ctx context.Context) (*session, error) {
	sessionContext, end := context.WithCancel(s.lifetime)
	live := &session{
		bidi:    s.client.stream.CallBidiStream(sessionContext),
		context: sessionContext,
		close:   end,
		runs:    make(chan runnerv1.RunRequest, s.slots),
		done:    make(chan struct{}),
		waiting: map[ackKey]chan runnerv1.Ack{},
	}
	// A cancelled context alone does not end a stream whose request is still
	// open; closing both sides does.
	context.AfterFunc(sessionContext, func() {
		_ = live.bidi.CloseRequest()
		_ = live.bidi.CloseResponse()
	})
	handshake, stopHandshake := context.WithTimeout(ctx, welcomeTimeout)
	defer stopHandshake()
	giveUp := context.AfterFunc(handshake, end)
	welcome, err := live.greet(s.hello)
	if !giveUp() {
		live.close()
		return nil, fmt.Errorf("the control plane did not welcome the stream: %w", handshake.Err())
	}
	if err != nil {
		live.close()
		return nil, err
	}
	if welcome.Welcome == nil {
		live.close()
		return nil, errors.New("the control plane answered a stream's hello without a welcome")
	}
	go live.read(s.stop, func(err error) {
		if s.lifetime.Err() == nil {
			fmt.Fprintf(s.log, "jidoka: the stream to the control plane at %s ended: %v\n", s.client.base, err)
		}
	})
	return live, nil
}

// greet sends the hello and returns the first answer.
func (s *session) greet(hello runnerv1.Hello) (*runnerv1.ControlMessage, error) {
	if err := s.bidi.Send(&runnerv1.RunnerMessage{Hello: &hello}); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	// A send the control plane refused leaves the reason to Receive.
	return s.bidi.Receive()
}

// read hands on each message until the stream ends: a run to the slot that
// waits for it, a Cancel to stop and an Ack to the call that waits for it.
func (s *session) read(stop func(string), ended func(error)) {
	for {
		message, err := s.bidi.Receive()
		if err != nil {
			s.end(err)
			ended(err)
			return
		}
		switch {
		case message.Run != nil:
			select {
			case s.runs <- *message.Run:
			case <-s.context.Done():
			}
		case message.Cancel != nil:
			stop(message.Cancel.RunID)
		case message.Ack != nil:
			s.deliver(*message.Ack)
		}
	}
}

func (s *session) end(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.done:
	default:
		s.err = err
		close(s.done)
	}
}

func (s *session) ended() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// send sends one message. When the stream has broken, it returns why.
func (s *session) send(message runnerv1.RunnerMessage) error {
	s.sending.Lock()
	err := s.bidi.Send(&message)
	s.sending.Unlock()
	if err == nil {
		return nil
	}
	s.close()
	<-s.done
	return &streamEnded{s.err}
}

// streamEnded is why a stream ended before the message sent on it was
// answered. The message goes again on the next stream, whatever ended this
// one, even a close of its own that came before the control plane's error.
type streamEnded struct{ err error }

func (e *streamEnded) Error() string { return e.err.Error() }

func (e *streamEnded) Unwrap() error { return e.err }

func (s *session) expect(key ackKey) chan runnerv1.Ack {
	waiter := make(chan runnerv1.Ack, 1)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waiting[key] = waiter
	return waiter
}

func (s *session) forget(key ackKey, waiter chan runnerv1.Ack) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.waiting[key] == waiter {
		delete(s.waiting, key)
	}
}

func (s *session) deliver(ack runnerv1.Ack) {
	key := ackKey{ack.RunID, ack.Of}
	s.mu.Lock()
	waiter, ok := s.waiting[key]
	delete(s.waiting, key)
	s.mu.Unlock()
	if ok {
		waiter <- ack
	}
}

func (s *stream) next(ctx context.Context) (*runnerv1.RunRequest, error) {
	live, err := s.session(ctx)
	if err != nil {
		return nil, err
	}
	if err := live.send(runnerv1.RunnerMessage{Ready: &runnerv1.Ready{}}); err != nil {
		return nil, err
	}
	select {
	case run := <-live.runs:
		return &run, nil
	case <-live.done:
		// A run sent just before the end is still this slot's.
		select {
		case run := <-live.runs:
			return &run, nil
		default:
			return nil, live.err
		}
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *stream) heartbeat(ctx context.Context, runID string) error {
	live, err := s.session(ctx)
	if err != nil {
		return err
	}
	return live.send(runnerv1.RunnerMessage{Heartbeat: &runnerv1.Heartbeat{RunID: runID}})
}

func (s *stream) sendEvents(ctx context.Context, runID string, events []json.RawMessage) (int64, error) {
	ack, err := s.ack(ctx, ackKey{runID, runnerv1.AckEvents}, runnerv1.RunnerMessage{Events: &runnerv1.Events{RunID: runID, Events: events}})
	return ack.Cursor, err
}

func (s *stream) complete(ctx context.Context, completion runnerv1.Completion) error {
	_, err := s.ack(ctx, ackKey{completion.RunID, runnerv1.AckCompletion}, runnerv1.RunnerMessage{Completion: &completion})
	return err
}

// ack sends a message the control plane answers with an Ack, and waits for it.
func (s *stream) ack(ctx context.Context, key ackKey, message runnerv1.RunnerMessage) (runnerv1.Ack, error) {
	live, err := s.session(ctx)
	if err != nil {
		return runnerv1.Ack{}, err
	}
	waiter := live.expect(key)
	defer live.forget(key, waiter)
	if err := live.send(message); err != nil {
		return runnerv1.Ack{}, err
	}
	select {
	case ack := <-waiter:
		return acknowledged(ack)
	case <-live.done:
		return runnerv1.Ack{}, &streamEnded{live.err}
	case <-ctx.Done():
		return runnerv1.Ack{}, ctx.Err()
	}
}
