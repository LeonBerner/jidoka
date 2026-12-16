package jobstore

import (
	"errors"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

var traceIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// traceRows lists a job's trace rows, decoded, oldest first.
func traceRows(t *testing.T, store *Store, jobID string) ([]Delivery, []TraceMessage) {
	t.Helper()
	var rows []Delivery
	var messages []TraceMessage
	for _, row := range deliveries(t, store, jobID) {
		if row.Kind != DeliverTrace {
			continue
		}
		var message TraceMessage
		if err := row.Decode(&message); err != nil {
			t.Fatal(err)
		}
		rows, messages = append(rows, row), append(messages, message)
	}
	return rows, messages
}

func TestAJobMadeWhileTracingIsOffHasNoTraceAndOwesNoSpans(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "trace:off")
	claim := claimRun(t, store, job)
	completeRun(t, store, claim.Run.ID, jobs.Failed)
	if _, err := store.Cancel(t.Context(), job.ID, "ana"); err == nil {
		t.Fatal("a failed job took a cancel")
	}

	if reload(t, store, job.ID).TraceID != "" {
		t.Error("a job made while tracing was off has a trace ID")
	}
	if rows, _ := traceRows(t, store, job.ID); len(rows) != 0 {
		t.Errorf("an untraced job owes %d trace rows", len(rows))
	}
}

func TestATracedJobGetsItsOwnRandomTraceID(t *testing.T) {
	store := openStore(t)
	store.SetTracing(true)
	first, second := createJob(t, store, "trace:a"), createJob(t, store, "trace:b")

	if !traceIDPattern.MatchString(first.TraceID) || first.TraceID == second.TraceID {
		t.Fatalf("trace IDs = %q and %q, want two different 32 hex digit IDs", first.TraceID, second.TraceID)
	}
	if got := reload(t, store, first.ID).TraceID; got != first.TraceID {
		t.Errorf("stored trace ID = %q, want %q", got, first.TraceID)
	}
	if claim := claimRun(t, store, first); claim.Job.TraceID != first.TraceID {
		t.Errorf("the claim's job has trace ID %q", claim.Job.TraceID)
	}
	// Turning tracing off leaves the job traced: its trace ID is part of it.
	store.SetTracing(false)
	if got := reload(t, store, first.ID).TraceID; got != first.TraceID {
		t.Errorf("trace ID after tracing was turned off = %q", got)
	}
}

func TestATracedJobOwesItsRunsSubtreeAndThenItsOwnSpan(t *testing.T) {
	store := openStore(t)
	store.SetTracing(true)
	job := createJob(t, store, "trace:end")
	claim := claimRun(t, store, job)
	completeRun(t, store, claim.Run.ID, jobs.Failed)
	at := reload(t, store, job.ID).UpdatedAt

	rows, messages := traceRows(t, store, job.ID)
	if len(rows) != 2 {
		t.Fatalf("trace rows = %+v, want the run and the job", rows)
	}
	if got, want := messages[0], (TraceMessage{TraceID: job.TraceID, Run: claim.Run.ID}); got != want {
		t.Errorf("run row = %+v, want %+v", got, want)
	}
	if got := messages[1]; got.TraceID != job.TraceID || got.Run != "" || got.State != jobs.Failed || !got.At.Equal(at) {
		t.Errorf("job row = %+v, want the job's trace, failed, at %v", got, at)
	}
	if rows[0].Key == rows[1].Key || rows[0].DeliveredAt != nil {
		t.Errorf("keys = %q and %q", rows[0].Key, rows[1].Key)
	}
}

func TestACancelledTracedJobOwesItsSpan(t *testing.T) {
	store := openStore(t)
	store.SetTracing(true)
	job := createJob(t, store, "trace:cancel")
	if _, err := store.Cancel(t.Context(), job.ID, "ana"); err != nil {
		t.Fatal(err)
	}

	_, messages := traceRows(t, store, job.ID)
	if len(messages) != 1 || messages[0].Run != "" || messages[0].State != jobs.Cancelled {
		t.Fatalf("trace rows = %+v, want the job span, cancelled", messages)
	}
}

// A run cancelled while it runs never moves its job, and adds nothing to its log. Its end still
// owes its subtree, once, whether its runner reports it or its lease runs out.
func TestARunCancelledWhileItRunsOwesItsSubtreeOnce(t *testing.T) {
	store := openStore(t)
	store.SetTracing(true)
	job := createJob(t, store, "trace:stop")
	cancelled := func() *Claim {
		t.Helper()
		claim := claimRun(t, store, job)
		if _, err := store.Cancel(t.Context(), job.ID, "ana"); err != nil {
			t.Fatal(err)
		}
		return claim
	}
	logged := func() int {
		t.Helper()
		events, err := store.Events(t.Context(), job.ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(events)
	}

	reported := cancelled()
	before := logged()
	if _, moved, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: reported.Run.ID, Status: runs.Cancelled}, jobstest.EndedAs(jobs.Done), nil, nil); err != nil || moved {
		t.Fatalf("CompleteRun: moved = %v, err = %v", moved, err)
	}
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: reported.Run.ID, Status: runs.Cancelled}, jobstest.EndedAs(jobs.Done), nil, nil); !errors.Is(err, runstore.ErrNotActive) {
		t.Fatalf("a second completion: %v", err)
	}
	if after := logged(); after != before {
		t.Errorf("the reported run's end logged %d events", after-before)
	}
	if _, _, err := store.Apply(t.Context(), job.ID, jobs.RunAgain{By: "ana", Touch: jobs.TouchRerun}); err != nil {
		t.Fatal(err)
	}
	lost := cancelled()
	before = logged()
	store.SetClock(func() time.Time { return time.Now().Add(time.Hour) })
	if _, moved, err := store.ExpireLease(t.Context(), lost.Run.ID, jobs.RunEnded{Retry: jobstest.Retrying}); err != nil || moved {
		t.Fatalf("ExpireLease: moved = %v, err = %v", moved, err)
	}
	if after := logged(); after != before {
		t.Errorf("the lost run's end logged %d events", after-before)
	}

	var runRows []string
	_, messages := traceRows(t, store, job.ID)
	for _, message := range messages {
		if message.Run != "" {
			runRows = append(runRows, message.Run)
		}
	}
	if want := []string{reported.Run.ID, lost.Run.ID}; !slices.Equal(runRows, want) {
		t.Errorf("run rows = %v, want %v", runRows, want)
	}
}

func TestACancelledRunOfAnUntracedJobOwesNoSpans(t *testing.T) {
	store := openStore(t)
	job := createJob(t, store, "trace:quiet")
	claim := claimRun(t, store, job)
	if _, err := store.Cancel(t.Context(), job.ID, "ana"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.CompleteRun(t.Context(), runstore.Completion{RunID: claim.Run.ID, Status: runs.Cancelled}, jobstest.EndedAs(jobs.Done), nil, nil); err != nil {
		t.Fatal(err)
	}
	if rows, _ := traceRows(t, store, job.ID); len(rows) != 0 {
		t.Errorf("an untraced job owes %d trace rows", len(rows))
	}
}

func TestATracedJobRunAgainSendsItsSpanAgainWithTheSameTrace(t *testing.T) {
	store := openStore(t)
	store.SetTracing(true)
	job := createJob(t, store, "trace:again")
	if _, err := store.Cancel(t.Context(), job.ID, "ana"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Apply(t.Context(), job.ID, jobs.RunAgain{By: "ana", Touch: jobs.TouchRerun}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Cancel(t.Context(), job.ID, "ana"); err != nil {
		t.Fatal(err)
	}

	rows, messages := traceRows(t, store, job.ID)
	if len(rows) != 2 || rows[0].Key == rows[1].Key || messages[0].TraceID != messages[1].TraceID {
		t.Fatalf("rows = %+v, want two job spans of one trace under two keys", rows)
	}
}

func TestATracedJobProjectsFromItsEventsAlone(t *testing.T) {
	store := openStore(t)
	store.SetTracing(true)
	everyEvent(t, store)
}

func TestRebuildProjectionsRestoresATraceID(t *testing.T) {
	store := openStore(t)
	store.SetTracing(true)
	job := createJob(t, store, "trace:rebuild")
	if _, err := store.q().ExecContext(t.Context(), `UPDATE jobs SET trace_id='' WHERE id=?`, job.ID); err != nil {
		t.Fatal(err)
	}

	rebuilt, err := store.RebuildProjections(t.Context())
	if err != nil || rebuilt.Changed != 1 {
		t.Fatalf("rebuilt = %+v, err = %v", rebuilt, err)
	}
	if got := reload(t, store, job.ID).TraceID; got != job.TraceID {
		t.Errorf("trace ID after a rebuild = %q, want %q", got, job.TraceID)
	}
}
