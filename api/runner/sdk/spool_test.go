package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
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

// testSpool is the spool of a run in a fresh directory, sent to sink.
func testSpool(t *testing.T, sink eventSink) *spool {
	t.Helper()
	path := filepath.Join(t.TempDir(), "runs", "run", "events.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	return &spool{runID: "run", path: path, link: sink}
}

func TestSpoolLostAckReplayAndPartialLine(t *testing.T) {
	sent := map[int64]bool{}
	calls := 0
	events := testSpool(t, func(_ context.Context, _ string, batch []json.RawMessage) (int64, error) {
		calls++
		for _, raw := range batch {
			var event runnerv1.RunEvent
			_ = json.Unmarshal(raw, &event)
			sent[event.Sequence] = true
		}
		if calls == 1 {
			return 0, connect.NewError(connect.CodeUnavailable, errors.New("ack lost"))
		}
		return lastSequence(batch), nil
	})
	path := events.path
	_ = os.WriteFile(path, []byte("{\"sequence\":1,\"type\":\"agent.activity\"}\n{\"sequence\":2,\"type\":\"agent.message\"}"), 0o600)
	if err := events.flush(context.Background()); err == nil {
		t.Fatal("lost ack accepted")
	}
	if err := events.flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || calls != 2 {
		t.Fatalf("partial event or no replay: %v %d", sent, calls)
	}
	file, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = file.WriteString("\n")
	file.Close()
	if err := events.flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 {
		t.Fatal("partial line not retried")
	}
	if err := events.flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatal("acked events resent")
	}
}

func TestSpoolSeeksAcknowledgedPrefix(t *testing.T) {
	calls := 0
	events := testSpool(t, func(_ context.Context, _ string, batch []json.RawMessage) (int64, error) {
		calls++
		return lastSequence(batch), nil
	})
	path := events.path
	_ = os.WriteFile(path, []byte("{\"sequence\":1,\"type\":\"run.started\"}\n"), 0o600)
	if err := events.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	// An already acknowledged prefix is not read or parsed again.
	file, _ := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o600)
	_, _ = file.WriteString("{\"sequence\":2,\"type\":\"run.completed\"}\n")
	file.Close()
	file, _ = os.OpenFile(path, os.O_RDWR, 0o600)
	_, _ = file.WriteAt([]byte("BROKEN"), 0)
	file.Close()
	if err := events.flush(t.Context()); err != nil {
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
	events := testSpool(t, func(context.Context, string, []json.RawMessage) (int64, error) {
		calls++
		return 0, nil
	})
	_ = os.WriteFile(events.path, []byte("{\"sequence\":1,\"type\":\"run.started\"}\n"), 0o600)
	for range 2 {
		if err := events.flush(t.Context()); err == nil {
			t.Fatal("an acknowledgment behind the batch was accepted")
		}
	}
	if calls != 2 {
		t.Fatalf("sent the batch %d times, want it sent again", calls)
	}
}

func TestFlushWithoutSpoolDoesNothing(t *testing.T) {
	events := testSpool(t, func(context.Context, string, []json.RawMessage) (int64, error) {
		t.Error("sent events without a spool")
		return 0, nil
	})
	if err := events.flush(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestSpoolStreamFinishesInFlightFlushOnStop(t *testing.T) {
	var mu sync.Mutex
	var received []int64
	calls := 0
	inFlight := make(chan struct{})
	release := make(chan struct{})
	events := testSpool(t, func(ctx context.Context, _ string, batch []json.RawMessage) (int64, error) {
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
	path := events.path
	if err := os.WriteFile(path, []byte("{\"sequence\":1,\"type\":\"run.completed\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	stopEvents := events.stream(t.Context(), time.Millisecond, 10*time.Second)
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

	if err := events.flush(t.Context()); err != nil {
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

func TestSpoolStreamCancelsInFlightFlushWhenContextEnds(t *testing.T) {
	inFlight := make(chan struct{})
	events := testSpool(t, func(ctx context.Context, _ string, _ []json.RawMessage) (int64, error) {
		select {
		case <-inFlight:
		default:
			close(inFlight)
		}
		<-ctx.Done()
		return 0, ctx.Err()
	})
	path := events.path
	if err := os.WriteFile(path, []byte("{\"sequence\":1,\"type\":\"run.started\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	stopEvents := events.stream(ctx, time.Millisecond, 10*time.Second)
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
