package agentrunner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
)

// eventSink is a link that only takes events, for the tests of the spool.
type eventSink func(ctx context.Context, runID string, events []json.RawMessage) (int64, error)

func (s eventSink) sendEvents(ctx context.Context, runID string, events []json.RawMessage) (int64, error) {
	return s(ctx, runID, events)
}

func (eventSink) next(context.Context) (*runnerv1.RunRequest, error) {
	return nil, errors.New("an event sink gives out no runs")
}

func (eventSink) heartbeat(context.Context, string) error { return nil }

func (eventSink) complete(context.Context, runnerv1.Completion) error { return nil }

// lastSequence is the sequence of the last event in a batch.
func lastSequence(events []json.RawMessage) int64 {
	var event runnerv1.RunEvent
	_ = json.Unmarshal(events[len(events)-1], &event)
	return event.Sequence
}

func spoolDaemon(t *testing.T, sink eventSink) *Daemon {
	t.Helper()
	return &Daemon{config: config.Runner{DataDirectory: t.TempDir()}, link: sink, log: io.Discard, eventInterval: time.Millisecond}
}

func TestSpoolLostAckReplayAndPartialLine(t *testing.T) {
	events := map[int64]bool{}
	calls := 0
	daemon := spoolDaemon(t, func(_ context.Context, _ string, batch []json.RawMessage) (int64, error) {
		calls++
		for _, raw := range batch {
			var event runnerv1.RunEvent
			_ = json.Unmarshal(raw, &event)
			events[event.Sequence] = true
		}
		if calls == 1 {
			return 0, connect.NewError(connect.CodeUnavailable, errors.New("ack lost"))
		}
		return lastSequence(batch), nil
	})
	path := daemon.eventSpool("run")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte("{\"sequence\":1,\"type\":\"agent.activity\"}\n{\"sequence\":2,\"type\":\"agent.message\"}"), 0o600)
	if err := daemon.flushRunEvents(context.Background(), "run"); err == nil {
		t.Fatal("lost ack accepted")
	}
	if err := daemon.flushRunEvents(context.Background(), "run"); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || calls != 2 {
		t.Fatalf("partial event or no replay: %v %d", events, calls)
	}
	file, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = file.WriteString("\n")
	file.Close()
	if err := daemon.flushRunEvents(context.Background(), "run"); err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatal("partial line not retried")
	}
	if err := daemon.flushRunEvents(context.Background(), "run"); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatal("acked events resent")
	}
}

func TestSpoolSeeksAcknowledgedPrefix(t *testing.T) {
	calls := 0
	daemon := spoolDaemon(t, func(_ context.Context, _ string, batch []json.RawMessage) (int64, error) {
		calls++
		return lastSequence(batch), nil
	})
	path := daemon.eventSpool("run")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte("{\"sequence\":1,\"type\":\"run.started\"}\n"), 0o600)
	if err := daemon.flushRunEvents(t.Context(), "run"); err != nil {
		t.Fatal(err)
	}
	// An already acknowledged prefix is not read or parsed again.
	file, _ := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o600)
	_, _ = file.WriteString("{\"sequence\":2,\"type\":\"run.completed\"}\n")
	file.Close()
	file, _ = os.OpenFile(path, os.O_RDWR, 0o600)
	_, _ = file.WriteAt([]byte("BROKEN"), 0)
	file.Close()
	if err := daemon.flushRunEvents(t.Context(), "run"); err != nil {
		t.Fatal(err)
	}
	var ack struct{ Cursor, Offset int64 }
	raw, _ := os.ReadFile(path + ".ack")
	_ = json.Unmarshal(raw, &ack)
	info, _ := os.Stat(path)
	if calls != 2 || ack.Cursor != 2 || ack.Offset != info.Size() {
		t.Fatalf("bad checkpoint: calls=%d ack=%+v", calls, ack)
	}
}

// An acknowledgment that stored less than the batch sent is not trusted, so
// the batch is sent again.
func TestSpoolDoesNotCheckpointPastWhatTheControlPlaneStored(t *testing.T) {
	calls := 0
	daemon := spoolDaemon(t, func(context.Context, string, []json.RawMessage) (int64, error) {
		calls++
		return 0, nil
	})
	path := daemon.eventSpool("run")
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte("{\"sequence\":1,\"type\":\"run.started\"}\n"), 0o600)
	for range 2 {
		if err := daemon.flushRunEvents(t.Context(), "run"); err == nil {
			t.Fatal("an acknowledgment behind the batch was accepted")
		}
	}
	if calls != 2 {
		t.Fatalf("sent the batch %d times, want it sent again", calls)
	}
}

func TestFlushWithoutSpoolDoesNothing(t *testing.T) {
	daemon := spoolDaemon(t, func(context.Context, string, []json.RawMessage) (int64, error) {
		t.Error("sent events without a spool")
		return 0, nil
	})
	if err := daemon.flushRunEvents(t.Context(), "run_missing"); err != nil {
		t.Fatal(err)
	}
}

func TestStreamRunEventsFinishesInFlightFlushOnStop(t *testing.T) {
	var mu sync.Mutex
	var received []int64
	calls := 0
	inFlight := make(chan struct{})
	release := make(chan struct{})
	daemon := spoolDaemon(t, func(ctx context.Context, _ string, batch []json.RawMessage) (int64, error) {
		mu.Lock()
		calls++
		callNum := calls
		for _, raw := range batch {
			var event runnerv1.RunEvent
			_ = json.Unmarshal(raw, &event)
			received = append(received, event.Sequence)
		}
		mu.Unlock()
		if callNum == 1 {
			close(inFlight)
			select {
			case <-release:
			case <-ctx.Done():
				return 0, ctx.Err()
			}
		}
		return lastSequence(batch), nil
	})
	path := daemon.eventSpool("run")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{\"sequence\":1,\"type\":\"run.completed\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	stopEvents := daemon.streamRunEvents(t.Context(), "run")
	select {
	case <-inFlight:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for in-flight flush")
	}

	stopped := make(chan struct{})
	go func() {
		stopEvents()
		close(stopped)
	}()

	// Give stopEvents a moment to cancel if it would abort in-flight flushes,
	// then let the control plane answer the flush in flight.
	select {
	case <-stopped:
	case <-time.After(25 * time.Millisecond):
	}
	close(release)

	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("stopEvents did not return")
	}
	// Stopping is idempotent.
	stopEvents()

	if err := daemon.flushRunEvents(t.Context(), "run"); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	gotCalls := calls
	gotReceived := append([]int64(nil), received...)
	mu.Unlock()
	if gotCalls != 1 || len(gotReceived) != 1 || gotReceived[0] != 1 {
		t.Fatalf("expected single flushed event without replay; calls=%d received=%v", gotCalls, gotReceived)
	}
}

func TestStreamRunEventsCancelsInFlightFlushWhenContextEnds(t *testing.T) {
	inFlight := make(chan struct{})
	daemon := spoolDaemon(t, func(ctx context.Context, _ string, _ []json.RawMessage) (int64, error) {
		select {
		case <-inFlight:
		default:
			close(inFlight)
		}
		<-ctx.Done()
		return 0, ctx.Err()
	})
	path := daemon.eventSpool("run")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{\"sequence\":1,\"type\":\"run.started\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	stopEvents := daemon.streamRunEvents(ctx, "run")
	select {
	case <-inFlight:
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("timed out waiting for in-flight flush")
	}

	cancel()
	stopped := make(chan struct{})
	go func() {
		stopEvents()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("stopEvents did not return after parent context cancellation")
	}
}
