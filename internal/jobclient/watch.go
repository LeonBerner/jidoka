// Package jobclient follows the changes of jobs through the API, for the commands and the terminal
// interface.
package jobclient

import (
	"context"
	"errors"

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

type Watch[Update any] struct{}

// WatchJobs watches each job until ctx is done, or until ends says that no new try can repair an error
// of the dial or of the stream. Worked says whether a connection gave a message before.
func WatchJobs(ctx context.Context, dial Dial, ends func(err error, worked bool) bool) *Watch[JobsUpdate] {
	return &Watch[JobsUpdate]{}
}

// WatchJob watches one job. It gives the events after since, or only new ones when since is nil.
func WatchJob(ctx context.Context, dial Dial, jobID string, since *int64, ends func(err error, worked bool) bool) *Watch[JobUpdate] {
	return &Watch[JobUpdate]{}
}

// Next waits until something happened. After the watch ended, it gives the updates that are left,
// and then each time the error that ended it.
func (w *Watch[Update]) Next() (Update, error) {
	var none Update
	return none, errors.New("the watch is not written yet")
}
