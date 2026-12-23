package planetest

import (
	"context"
	"io"
	"testing"
	"time"

	"connectrpc.com/connect"
)

// Stream reads what a method such as client.Jobs.WatchJobs sends.
type Stream[A any] struct {
	t        testing.TB
	messages chan *A
	ended    chan error
	// Close leaves the stream, as a client that goes away does.
	Close func()
}

// Watch opens a stream, which closes when the test ends.
func Watch[Q, A any](t testing.TB, method func(context.Context, *connect.Request[Q]) (*connect.ServerStreamForClient[A], error), message *Q) *Stream[A] {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	stream := &Stream[A]{t: t, messages: make(chan *A, 256), ended: make(chan error, 1), Close: cancel}
	opened := make(chan error, 1)
	go func() {
		source, err := method(ctx, connect.NewRequest(message))
		opened <- err
		if err != nil {
			return
		}
		defer source.Close()
		for source.Receive() {
			stream.messages <- source.Msg()
		}
		if err = source.Err(); err == nil {
			err = io.EOF
		}
		stream.ended <- err
	}()
	select {
	case err := <-opened:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(patience):
		t.Fatalf("the stream did not open in %s", patience)
	}
	return stream
}

// Next waits for a message that matters to the test, and skips the others.
func (s *Stream[A]) Next(matters func(*A) bool) *A {
	s.t.Helper()
	late := time.After(patience)
	for {
		select {
		case message := <-s.messages:
			if matters(message) {
				return message
			}
		case err := <-s.ended:
			s.t.Fatalf("the stream ended: %v", err)
		case <-late:
			s.t.Fatalf("no such message arrived in %s", patience)
		}
	}
}

// End waits until the control plane ends the stream. It gives the messages that
// Next did not read, and why the stream ended.
func (s *Stream[A]) End() (unread []*A, why error) {
	s.t.Helper()
	select {
	case why = <-s.ended:
	case <-time.After(patience):
		s.t.Fatalf("the stream did not end in %s", patience)
	}
	for len(s.messages) > 0 {
		unread = append(unread, <-s.messages)
	}
	return unread, why
}
