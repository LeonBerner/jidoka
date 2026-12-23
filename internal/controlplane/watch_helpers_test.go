package controlplane

import (
	"context"
	"io"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
)

const arrives = 3 * time.Second

type messages[T any] struct {
	t       *testing.T
	results chan result[T]
	cancel  context.CancelFunc
}

type result[T any] struct {
	message *T
	err     error
	at      time.Time
}

func readStream[T any](t *testing.T, open func(context.Context) (*connect.ServerStreamForClient[T], error)) *messages[T] {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	stream, err := open(ctx)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	m := &messages[T]{t: t, results: make(chan result[T], 256), cancel: cancel}
	go func() {
		defer stream.Close()
		for stream.Receive() {
			m.results <- result[T]{message: stream.Msg(), at: time.Now()}
		}
		err := stream.Err()
		if err == nil {
			err = io.EOF
		}
		m.results <- result[T]{err: err, at: time.Now()}
	}()
	t.Cleanup(cancel)
	return m
}

func (m *messages[T]) next() result[T] {
	m.t.Helper()
	select {
	case r := <-m.results:
		if r.err != nil {
			m.t.Fatalf("the stream ended: %v", r.err)
		}
		return r
	case <-time.After(arrives):
		m.t.Fatal("no message arrived")
		return result[T]{}
	}
}

func (f *fixture) streamClient() jidokav1connect.JobServiceClient {
	return jidokav1connect.NewJobServiceClient(f.http.Client(), f.http.URL+"/api")
}

func (f *fixture) watchJobs(t *testing.T) *messages[jidokav1.WatchJobsResponse] {
	t.Helper()
	return readStream(t, func(ctx context.Context) (*connect.ServerStreamForClient[jidokav1.WatchJobsResponse], error) {
		return f.streamClient().WatchJobs(ctx, withToken(connect.NewRequest(&jidokav1.WatchJobsRequest{}), f.token))
	})
}
