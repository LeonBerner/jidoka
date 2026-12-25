package controlplane

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	eventsv1 "github.com/LeonBerner/jidoka/api/events/v1"
	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/apicall"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

const (
	watchBatchInterval = 250 * time.Millisecond
	// A proxy or tunnel can close a response that sends nothing for a while.
	// Cloudflare does so after about two minutes.
	watchKeepalive     = 30 * time.Second
	defaultSendTimeout = 30 * time.Second
	watchEventPage     = 200
)

type streamKey struct{}

type streamWriter struct {
	controller *http.ResponseController
	timeout    time.Duration
}

// The server's timeouts bound a unary call and would end a stream after two
// minutes. Each message gets its own write deadline instead (see send).
func outliveTimeouts(sendTimeout time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		controller := http.NewResponseController(w)
		_ = controller.SetReadDeadline(time.Time{})
		_ = controller.SetWriteDeadline(time.Time{})
		writer := streamWriter{controller: controller, timeout: sendTimeout}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), streamKey{}, writer)))
	})
}

// On HTTP/2 a deadline that passes resets the stream even while it sends
// nothing. So send clears the deadline after the write.
func send[Message any](ctx context.Context, stream interface{ Send(*Message) error }, message *Message) error {
	writer, ok := ctx.Value(streamKey{}).(streamWriter)
	if !ok {
		return stream.Send(message)
	}
	_ = writer.controller.SetWriteDeadline(time.Now().Add(writer.timeout))
	err := stream.Send(message)
	_ = writer.controller.SetWriteDeadline(time.Time{})
	return err
}

type watchStream[Message any] struct {
	ctx       context.Context
	stream    interface{ Send(*Message) error }
	heartbeat func() *Message
	closed    <-chan struct{}
	quiet     *time.Timer
}

func newWatchStream[Message any](ctx context.Context, f *feed, stream interface{ Send(*Message) error }, heartbeat func() *Message) *watchStream[Message] {
	return &watchStream[Message]{ctx: ctx, stream: stream, heartbeat: heartbeat, closed: f.closed, quiet: time.NewTimer(watchKeepalive)}
}

func (o *watchStream[Message]) send(message *Message) error {
	o.quiet.Reset(watchKeepalive)
	return send(o.ctx, o.stream, message)
}

func (o *watchStream[Message]) follow(w *watcher, onBatch func([]change) error) error {
	pause := func(wake <-chan struct{}, timer <-chan time.Time) error {
		for {
			select {
			case <-o.ctx.Done():
				return o.ctx.Err()
			case <-o.closed:
				return connect.NewError(connect.CodeUnavailable, errors.New("jidoka is shutting down"))
			case <-o.quiet.C:
				// A heartbeat keeps the stream open past a proxy's idle timeout, so the caller
				// must still be allowed to watch.
				if err := recheck(o.ctx); err != nil {
					return err
				}
				if err := o.send(o.heartbeat()); err != nil {
					return err
				}
			case <-wake:
				return nil
			case <-timer:
				return nil
			}
		}
	}
	for {
		if err := pause(w.wake, nil); err != nil {
			return err
		}
		batch := w.take()
		if len(batch) == 0 {
			continue
		}
		if err := recheck(o.ctx); err != nil {
			return err
		}
		if err := onBatch(batch); err != nil {
			return err
		}
		if err := pause(nil, time.After(watchBatchInterval)); err != nil {
			return err
		}
	}
}

func (a jobAPI) WatchJobs(ctx context.Context, _ *connect.Request[jidokav1.WatchJobsRequest], stream *connect.ServerStream[jidokav1.WatchJobsResponse]) error {
	s := a.server
	// Subscribe before the first message, so a client that reads its jobs after
	// it misses no change.
	w, cancel := s.feed.watch("")
	defer cancel()
	out := newWatchStream(ctx, s.feed, stream, func() *jidokav1.WatchJobsResponse {
		return &jidokav1.WatchJobsResponse{Heartbeat: true}
	})
	if err := out.send(&jidokav1.WatchJobsResponse{}); err != nil {
		return err
	}
	return out.follow(w, func(batch []change) error {
		named := map[string]bool{}
		for _, c := range batch {
			if c.output || named[c.job] {
				continue
			}
			named[c.job] = true
			// A job that is gone is named too, since nothing of it is left to hide.
			job, err := s.store.Job(ctx, c.job)
			if err == nil {
				may, err := s.callers.MayRead(ctx, job.Repo)
				if code := connect.CodeOf(err); err == nil && !may || code == connect.CodeNotFound || code == connect.CodeUnavailable {
					continue
				}
				if err != nil {
					return err
				}
			}
			if err != nil && !errors.Is(err, jobstore.ErrNotFound) {
				return apicall.Error(err)
			}
			if err := out.send(&jidokav1.WatchJobsResponse{JobId: c.job}); err != nil {
				return err
			}
		}
		return nil
	})
}

func (a jobAPI) WatchJob(ctx context.Context, request *connect.Request[jidokav1.WatchJobRequest], stream *connect.ServerStream[jidokav1.WatchJobResponse]) error {
	s, jobID := a.server, request.Msg.JobId
	// Subscribe before reading anything. Then a change that commits after this
	// point is read below or wakes the loop.
	w, cancel := s.feed.watch(jobID)
	defer cancel()
	if _, err := s.callers.ReadableJob(ctx, jobID); err != nil {
		return err
	}
	last, err := s.store.LastEventSeq(ctx, jobID)
	if err != nil {
		return apicall.Error(err)
	}
	sent := last
	if request.Msg.SinceSeq != nil {
		if sent = *request.Msg.SinceSeq; sent < 0 || sent > last {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("since_seq %d is not in the log of job %q, which ends at %d", sent, jobID, last))
		}
	}
	out := newWatchStream(ctx, s.feed, stream, func() *jidokav1.WatchJobResponse {
		return &jidokav1.WatchJobResponse{Seq: sent, Heartbeat: true}
	})
	if err := out.send(&jidokav1.WatchJobResponse{Seq: sent}); err != nil {
		return err
	}
	catchUp := func() error {
		for {
			records, err := s.store.EventsAfter(ctx, jobID, sent, watchEventPage)
			if err != nil {
				return apicall.Error(err)
			}
			for _, record := range records {
				if err := out.send(&jidokav1.WatchJobResponse{Seq: record.Seq, Event: jobEvent(record)}); err != nil {
					return err
				}
				sent = record.Seq
			}
			if len(records) < watchEventPage {
				return nil
			}
		}
	}
	if err := catchUp(); err != nil {
		return err
	}
	return out.follow(w, func(batch []change) error {
		if _, err := s.callers.ReadableJob(ctx, jobID); err != nil {
			return err
		}
		if err := catchUp(); err != nil {
			return err
		}
		runs := map[string]bool{}
		for _, c := range batch {
			if c.run != "" {
				if !runs[c.run] {
					runs[c.run] = true
					if err := out.send(&jidokav1.WatchJobResponse{Seq: sent, RunId: c.run}); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
}

func jobEvent(record eventsv1.Record) *jidokav1.JobEvent {
	return &jidokav1.JobEvent{
		Seq:     record.Seq,
		Type:    string(record.Type),
		Version: int32(record.Version),
		Actor:   record.Actor,
		At:      timestamppb.New(record.At),
		Body:    string(record.Body),
	}
}
