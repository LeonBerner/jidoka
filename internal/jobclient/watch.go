// Package jobclient follows the changes of jobs through the API, for the commands and the terminal
// interface.
package jobclient

import (
	"context"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
)

// Streams is the part of the API that a watch needs.
type Streams interface {
	WatchJobs(context.Context, *connect.Request[tsunev1.WatchJobsRequest]) (*connect.ServerStreamForClient[tsunev1.WatchJobsResponse], error)
	WatchJob(context.Context, *connect.Request[tsunev1.WatchJobRequest]) (*connect.ServerStreamForClient[tsunev1.WatchJobResponse], error)
}

// Dial finds the control plane. A watch dials for each connection, because a server that starts again
// can have another address and another revision.
type Dial func(context.Context) (Streams, error)

type State int

const (
	Trying State = iota
	Connected
	Lost
)

// Connection is the connection as it is now. Why says why the last one was lost, and is nil while
// the state is Connected.
type Connection struct {
	State State
	Why   error
}

// JobsUpdate is what happened since the last call of Next. ReadAgain says that a new connection
// watches, so the caller has to read its jobs again. Changed names each job that changed once.
type JobsUpdate struct {
	Connection Connection
	ReadAgain  bool
	Changed    []string
}

// JobUpdate is what happened to one job since the last call of Next. ReadAgain says that a new
// connection watches, so the caller has to read the job and the output of its runs again. Events
// has each event once and in order. Runs names each run that changed or sent output once.
type JobUpdate struct {
	Connection Connection
	ReadAgain  bool
	Events     []*tsunev1.JobEvent
	Runs       []string
}

// Watch can miss a change that the server could not check with the forge, so read the jobs again now
// and then.
type Watch[Update any] struct {
	inbox  *inbox
	update func(news) Update
}

// WatchJobs watches each job until ctx is done, or until ends says that no new try can repair an error.
// Worked says whether a connection gave a message before.
func WatchJobs(ctx context.Context, dial Dial, ends func(err error, worked bool) bool) *Watch[JobsUpdate] {
	open := func(ctx context.Context, streams Streams) (receive, error) {
		stream, err := streams.WatchJobs(ctx, connect.NewRequest(&tsunev1.WatchJobsRequest{}))
		if err != nil {
			return nil, err
		}
		return receiveFrom(stream, func(told *tsunev1.WatchJobsResponse) message { return message{name: told.JobId} }), nil
	}
	return start(ctx, follower{dial, open, ends}, func(n news) JobsUpdate {
		return JobsUpdate{Connection: n.connection, ReadAgain: n.readAgain, Changed: n.names}
	})
}

// WatchJob watches one job. It gives the events after since, or only new ones when since is nil.
func WatchJob(ctx context.Context, dial Dial, jobID string, since *int64, ends func(err error, worked bool) bool) *Watch[JobUpdate] {
	if since != nil {
		since = new(*since)
	}
	open := func(ctx context.Context, streams Streams) (receive, error) {
		stream, err := streams.WatchJob(ctx, connect.NewRequest(&tsunev1.WatchJobRequest{JobId: jobID, SinceSeq: since}))
		if err != nil {
			return nil, err
		}
		return receiveFrom(stream, func(told *tsunev1.WatchJobResponse) message {
			if since == nil {
				since = new(told.Seq)
			}
			if told.Event == nil || told.Event.Seq <= *since {
				return message{name: told.RunId}
			}
			since = new(told.Event.Seq)
			return message{name: told.RunId, event: told.Event}
		}), nil
	}
	return start(ctx, follower{dial, open, ends}, func(n news) JobUpdate {
		return JobUpdate{Connection: n.connection, ReadAgain: n.readAgain, Events: n.events, Runs: n.names}
	})
}

func start[Update any](ctx context.Context, follow follower, update func(news) Update) *Watch[Update] {
	to := newInbox()
	leave := context.AfterFunc(ctx, func() { to.stop(ctx.Err()) })
	go func() {
		if err := follow.run(ctx, to); err != nil && leave() {
			to.finish(err)
		}
	}()
	return &Watch[Update]{inbox: to, update: update}
}

// Next waits until something happened. After the watch ended, it gives the updates that are left,
// and then each time the error that ended it.
func (w *Watch[Update]) Next() (Update, error) {
	told, err := w.inbox.next()
	if err != nil {
		var none Update
		return none, err
	}
	return w.update(told), nil
}
