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
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

const (
	// watchBatchInterval is the shortest time between two batches a stream sends,
	// so a burst of changes is one batch and a page that reads again after each
	// one is not flooded.
	watchBatchInterval = 250 * time.Millisecond
	// watchKeepalive is the longest a watch stays quiet. A proxy or tunnel may
	// close a response that sends nothing for a while, Cloudflare after about
	// two minutes, so a watch that has sent nothing for this long sends a
	// heartbeat.
	watchKeepalive = 30 * time.Second
	// defaultSendTimeout is how long one message of a stream may take to reach
	// its client. A stream lives as long as its client reads it, and a client
	// that stops reading is dropped.
	defaultSendTimeout = 30 * time.Second
	// watchEventPage is how many events WatchJob reads at a time, so a client
	// that replays a long log never holds it all in memory.
	watchEventPage = 200
)

// streamKey holds the streamWriter of a stream.
type streamKey struct{}

// streamWriter sets the write deadline of each message of one stream.
type streamWriter struct {
	controller *http.ResponseController
	timeout    time.Duration
}

// outliveTimeouts lets a stream live past the server's read and write timeouts,
// which bound a unary call and would end a stream after two minutes. Each
// message gets its own write deadline instead (see send).
func (s *Server) outliveTimeouts(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		controller := http.NewResponseController(w)
		_ = controller.SetReadDeadline(time.Time{})
		_ = controller.SetWriteDeadline(time.Time{})
		writer := streamWriter{controller: controller, timeout: s.sendTimeout}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), streamKey{}, writer)))
	})
}

// send writes one message to a stream, which Connect flushes at once. The client
// gets the server's send timeout to take it. The deadline ends with the write:
// on HTTP/2 a deadline that passes resets the stream even while it sends
// nothing, so one left set would end a stream that is quiet for that long.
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

// watchStream sends the messages of one watch, and its heartbeat whenever it
// has sent nothing for watchKeepalive.
type watchStream[Message any] struct {
	ctx       context.Context
	stream    interface{ Send(*Message) error }
	heartbeat func() *Message
	closed    <-chan struct{} // the feed's, closed when the server shuts down
	quiet     *time.Timer     // fires once the stream has sent nothing for watchKeepalive
}

func newWatchStream[Message any](ctx context.Context, f *feed, stream interface{ Send(*Message) error }, heartbeat func() *Message) *watchStream[Message] {
	return &watchStream[Message]{ctx: ctx, stream: stream, heartbeat: heartbeat, closed: f.closed, quiet: time.NewTimer(watchKeepalive)}
}

// send sends one message, and the stream's quiet time starts again.
func (o *watchStream[Message]) send(message *Message) error {
	o.quiet.Reset(watchKeepalive)
	return send(o.ctx, o.stream, message)
}

// follow calls onBatch with the changes the watcher takes each time it is
// woken, at most once per watchBatchInterval, until the client leaves, the
// server shuts down, the caller may no longer watch, or onBatch or a heartbeat
// fails.
func (o *watchStream[Message]) follow(w *watcher, onBatch func([]change) error) error {
	// pause waits for a wake or a timer, and a nil channel never fires. A
	// stream quiet for watchKeepalive sends its heartbeat meanwhile.
	pause := func(wake <-chan struct{}, timer <-chan time.Time) error {
		for {
			select {
			case <-o.ctx.Done():
				return o.ctx.Err()
			case <-o.closed:
				return connect.NewError(connect.CodeUnavailable, errors.New("jidoka is shutting down"))
			case <-o.quiet.C:
				// A heartbeat keeps a stream open past a proxy's idle timeout,
				// which used to make the client reconnect and sign in again,
				// so the caller must still be allowed to watch.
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

// WatchJobs streams the ID of each job that changes.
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
			if err := out.send(&jidokav1.WatchJobsResponse{JobId: c.job}); err != nil {
				return err
			}
		}
		return nil
	})
}

// WatchJob streams one job's event log and names the runs that change.
func (a jobAPI) WatchJob(ctx context.Context, request *connect.Request[jidokav1.WatchJobRequest], stream *connect.ServerStream[jidokav1.WatchJobResponse]) error {
	s, jobID := a.server, request.Msg.JobId
	// Subscribe before reading anything. The database is the truth and the feed
	// only a wake-up, so a change that commits after this point is either read
	// below or wakes the loop, and none is lost.
	w, cancel := s.feed.watch(jobID)
	defer cancel()
	if _, err := s.store.Job(ctx, jobID); err != nil {
		return lookupError("job", jobID, err)
	}
	last, err := s.store.LastEventSeq(ctx, jobID)
	if err != nil {
		return apiError(err)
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
				return apiError(err)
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
				continue
			}
			// A change to the job itself may be its deletion.
			if _, err := s.store.Job(ctx, jobID); errors.Is(err, jobstore.ErrNotFound) {
				return lookupError("job", jobID, err)
			}
		}
		return nil
	})
}

// jobEvent is a record of a job's log as the contract names it.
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
