package jobclient

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"

	"connectrpc.com/connect"
)

const (
	// The server sends a heartbeat after 30 seconds in which it sent nothing.
	longestSilence = 90 * time.Second

	firstWait   = time.Second
	longestWait = 30 * time.Second
)

var (
	errSilent = errors.New("the control plane sent nothing for " + longestSilence.String())
	errClosed = errors.New("the control plane closed the stream")
)

type receive func() (message, error)

func receiveFrom[Message any](stream *connect.ServerStreamForClient[Message], read func(*Message) message) receive {
	return func() (message, error) {
		if stream.Receive() {
			return read(stream.Msg()), nil
		}
		_ = stream.Close()
		if err := stream.Err(); err != nil {
			return message{}, err
		}
		return message{}, errClosed
	}
}

type follower struct {
	dial Dial
	open func(context.Context, Streams) (receive, error)
	ends func(err error, worked bool) bool
}

// run gives the error that no new try can repair, or nil when ctx is done.
func (f follower) run(ctx context.Context, to *inbox) error {
	wait, worked := firstWait, false
	for {
		since, err := f.connection(ctx, to)
		worked = worked || !since.IsZero()
		if ctx.Err() != nil {
			return nil
		}
		if f.ends(err, worked) {
			return err
		}
		to.connectionIs(Lost, err)
		// A stream that breaks early must not make the wait short, or a broken server gets a call each second.
		if !since.IsZero() && time.Since(since) >= longestWait {
			wait = firstWait
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait/2 + rand.N(wait)):
		}
		wait = min(2*wait, longestWait)
		to.connectionIs(Trying, err)
	}
}

// connection takes messages until the connection is lost, and since is the time of the first one.
func (f follower) connection(ctx context.Context, to *inbox) (since time.Time, lost error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	silence := time.AfterFunc(longestSilence, func() { cancel(errSilent) })
	defer silence.Stop()
	defer func() {
		if context.Cause(ctx) == errSilent {
			lost = errSilent
		}
	}()

	streams, err := f.dial(ctx)
	if err != nil {
		return since, err
	}
	next, err := f.open(ctx, streams)
	if err != nil {
		return since, err
	}
	for {
		silence.Reset(longestSilence)
		told, err := next()
		// The time in which the caller does not read is no silence of the server.
		silence.Stop()
		if err != nil {
			return since, err
		}
		if since.IsZero() {
			since = time.Now()
			to.connectionIs(Connected, nil)
		}
		to.take(told)
	}
}
