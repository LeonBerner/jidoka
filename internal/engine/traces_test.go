package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database/databasetest"
	"github.com/LeonBerner/jidoka/internal/factory"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/traces"
)

// recordingExporter is a collector that remembers what it was sent. fail makes the next
// exports fail.
type recordingExporter struct {
	mu    sync.Mutex
	sent  [][]traces.Span
	fail  []error
	calls int
}

func (r *recordingExporter) Export(_ context.Context, spans []traces.Span) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if len(r.fail) > 0 {
		err := r.fail[0]
		r.fail = r.fail[1:]
		return err
	}
	r.sent = append(r.sent, spans)
	return nil
}

func (r *recordingExporter) spans() []traces.Span {
	r.mu.Lock()
	defer r.mu.Unlock()
	var all []traces.Span
	for _, batch := range r.sent {
		all = append(all, batch...)
	}
	return all
}

func tracingEngine(t *testing.T) (*Engine, *recordingExporter) {
	t.Helper()
	e := newEngine(t)
	e.Store.SetTracing(true)
	exporter := &recordingExporter{}
	e.Traces = exporter
	return e, exporter
}

func traceRows(t *testing.T, e *Engine, jobID string) []jobstore.Delivery {
	t.Helper()
	rows, err := e.Store.Deliveries(t.Context(), jobID)
	if err != nil {
		t.Fatal(err)
	}
	var kept []jobstore.Delivery
	for _, row := range rows {
		if row.Kind == jobstore.DeliverTrace {
			kept = append(kept, row)
		}
	}
	return kept
}

func TestEachStepOfATracedRunCarriesItsSpansTraceparent(t *testing.T) {
	e, _ := tracingEngine(t)
	job := newJob(t, e, "api")
	request := assignRun(t, e)

	trace, err := traces.ParseTraceID(job.TraceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(request.Steps) != len(testPipeline().Steps) {
		t.Fatalf("steps = %d", len(request.Steps))
	}
	for position, step := range request.Steps {
		want := traces.TraceParent(trace, trace.StepSpan(request.RunID, position))
		if step.TraceParent != want {
			t.Errorf("step %d (%s) has traceparent %q, want %q", position, step.Name, step.TraceParent, want)
		}
	}
}

func TestAnUntracedRunsStepsCarryNoTraceparent(t *testing.T) {
	e := newEngine(t)
	newJob(t, e, "api")
	for _, step := range assignRun(t, e).Steps {
		if step.TraceParent != "" {
			t.Errorf("step %s has traceparent %q", step.Name, step.TraceParent)
		}
	}
}

func TestDeliverExportsTheRunAndThenTheJobAsOneTrace(t *testing.T) {
	e, exporter := tracingEngine(t)
	job := newJob(t, e, "api")
	// The run lasts from started to started+10s, and its steps happen inside it.
	started := time.Now().Add(-time.Minute).UTC().Truncate(time.Millisecond)
	clock := started
	e.Store.SetClock(func() time.Time { return clock })
	request := assignRun(t, e)
	clock = started.Add(10 * time.Second)
	tokens := int64(77)
	completion := runnerv1.Completion{State: string(runs.Failed), Error: "SECRET boom", Stages: []runnerv1.StageResult{
		{Name: "checkout", Kind: "run", State: "succeeded", StartedAt: started, DurationMillis: 1000},
		{Name: "work", Kind: "agent", State: "failed", StartedAt: started.Add(time.Second), DurationMillis: 5000, Error: "SECRET boom",
			Agents: []runnerv1.Agent{{Name: "default", Harness: "claude", Model: "sonnet", StartedAt: started.Add(time.Second), EndedAt: started.Add(6 * time.Second), InputTokens: &tokens}}},
		{Name: "merge", Kind: "run", State: runnerv1.StageSkipped},
	}}
	if err := e.Complete(t.Context(), request.RunID, completion); err != nil {
		t.Fatal(err)
	}

	deliver(t, e)

	trace, _ := traces.ParseTraceID(job.TraceID)
	byName := map[string]traces.Span{}
	for _, span := range exporter.spans() {
		if span.Trace != trace {
			t.Errorf("span %q is in trace %s, want the job's %s", span.Name, span.Trace, trace)
		}
		byName[span.Name] = span
	}
	for _, name := range []string{"job", "run", "step checkout", "step work", "invoke_agent default"} {
		if _, ok := byName[name]; !ok {
			t.Errorf("no span %q in %v", name, byName)
		}
	}
	if _, ok := byName["step merge"]; ok {
		t.Error("a step that never ran has a span")
	}
	if byName["run"].Parent != byName["job"].ID || byName["step work"].Parent != byName["run"].ID || byName["invoke_agent default"].Parent != byName["step work"].ID {
		t.Error("the spans are not parented job, run, step, agent")
	}
	if byName["step work"].ID != trace.StepSpan(request.RunID, 1) {
		t.Error("the step's span is not the one its traceparent named")
	}
	if got := byName["job"].Status; got.Code != traces.Error || got.Description != "failed" {
		t.Errorf("a failed job's status = %+v", got)
	}
	if got := byName["invoke_agent default"].Start; !got.Equal(started.Add(time.Second)) {
		t.Errorf("the agent starts at %v, want what the runner reported", got)
	}
	for _, span := range exporter.spans() {
		if span.Status.Description != "" && span.Status.Description != "failed" {
			t.Errorf("span %q status %q is more than a state", span.Name, span.Status.Description)
		}
	}
	for _, row := range traceRows(t, e, job.ID) {
		if row.DeliveredAt == nil {
			t.Errorf("trace row %s was not delivered", row.Key)
		}
	}

	before := len(exporter.spans())
	deliver(t, e)
	if len(exporter.spans()) != before {
		t.Error("a delivered trace row was sent again")
	}
}

// A person who cancels a traced job while its run runs still finds that run in the job's
// trace: the run its runner stops and reports, with the steps it ran.
func TestARunCancelledWhileItRunsIsExportedWithItsSteps(t *testing.T) {
	e, exporter := tracingEngine(t)
	job := newJob(t, e, "api")
	started := time.Now().Add(-time.Minute).UTC().Truncate(time.Millisecond)
	clock := started
	e.Store.SetClock(func() time.Time { return clock })
	request := assignRun(t, e)
	if _, err := e.Store.Cancel(t.Context(), job.ID, "ana"); err != nil {
		t.Fatal(err)
	}
	clock = started.Add(10 * time.Second)
	completion := runnerv1.Completion{State: string(runs.Cancelled), Stages: []runnerv1.StageResult{
		{Name: "checkout", Kind: "run", State: "succeeded", StartedAt: started, DurationMillis: 1000},
		{Name: "work", Kind: "agent", State: string(runs.Cancelled), StartedAt: started.Add(time.Second), DurationMillis: 5000},
		{Name: "merge", Kind: "run", State: runnerv1.StageSkipped},
	}}
	if err := e.Complete(t.Context(), request.RunID, completion); err != nil {
		t.Fatal(err)
	}

	deliver(t, e)

	trace, _ := traces.ParseTraceID(job.TraceID)
	sent := map[traces.SpanID]traces.Span{}
	for _, span := range exporter.spans() {
		sent[span.ID] = span
	}
	run := trace.SpanID("run", request.RunID)
	for name, id := range map[string]traces.SpanID{
		"job": trace.SpanID("job"), "run": run,
		"step checkout": trace.StepSpan(request.RunID, 0), "step work": trace.StepSpan(request.RunID, 1),
	} {
		if span, ok := sent[id]; !ok || span.Name != name {
			t.Errorf("no span %q among %d exported", name, len(sent))
		}
	}
	if sent[run].Parent != trace.SpanID("job") || sent[trace.StepSpan(request.RunID, 1)].Parent != run {
		t.Error("the cancelled run's spans are not parented job, run, step")
	}
	if got := sent[run].Attrs; !slices.Contains(got, traces.String("jidoka.run.state", string(runs.Cancelled))) {
		t.Errorf("run span attributes = %v, want the run cancelled", got)
	}
}

func TestAFailedExportIsRetriedWithTheSameSpans(t *testing.T) {
	e, exporter := tracingEngine(t)
	exporter.fail = []error{errors.New("collector is down")}
	job := newJob(t, e, "api")
	if _, err := e.Store.Cancel(t.Context(), job.ID, "ana"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(time.Minute)
	e.now = func() time.Time { return now }

	deliver(t, e)
	rows := traceRows(t, e, job.ID)
	if len(rows) != 1 || rows[0].DeliveredAt != nil || rows[0].Attempts != 1 || rows[0].LastError != "collector is down" {
		t.Fatalf("rows = %+v, want one that failed once", rows)
	}

	now = now.Add(time.Hour)
	deliver(t, e)
	spans := exporter.spans()
	if len(spans) != 1 || spans[0].Name != "job" || spans[0].Status.Code == traces.Error {
		t.Fatalf("spans = %+v, want the cancelled job's span", spans)
	}
	trace, _ := traces.ParseTraceID(job.TraceID)
	if spans[0].ID != trace.SpanID("job") || spans[0].Parent != (traces.SpanID{}) {
		t.Errorf("job span = %+v", spans[0])
	}
}

// A collector that refuses a trace's spans for good ends the row with the reason kept, and
// is not asked again.
func TestASpanExportThatIsPermanentEndsTheRow(t *testing.T) {
	e, exporter := tracingEngine(t)
	exporter.fail = []error{fmt.Errorf("%w: the collector answered 400 Bad Request", traces.ErrPermanent)}
	job := newJob(t, e, "api")
	if _, err := e.Store.Cancel(t.Context(), job.ID, "ana"); err != nil {
		t.Fatal(err)
	}

	deliver(t, e)

	rows := traceRows(t, e, job.ID)
	if len(rows) != 1 || rows[0].DeliveredAt == nil || !strings.Contains(rows[0].LastError, "400 Bad Request") || exporter.calls != 1 {
		t.Fatalf("rows = %+v after %d exports, want one dropped with its error", rows, exporter.calls)
	}
	e.now = func() time.Time { return time.Now().Add(24 * time.Hour) }
	deliver(t, e)
	if exporter.calls != 1 {
		t.Errorf("a dropped row was exported again: %d exports", exporter.calls)
	}
}

func TestTraceRowsWaitWhileNoCollectorIsConfigured(t *testing.T) {
	e, exporter := tracingEngine(t)
	e.Traces = nil
	job := newJob(t, e, "api")
	if _, err := e.Store.Cancel(t.Context(), job.ID, "ana"); err != nil {
		t.Fatal(err)
	}
	deliver(t, e)
	if rows := traceRows(t, e, job.ID); len(rows) != 1 || rows[0].DeliveredAt != nil || rows[0].Attempts != 0 {
		t.Fatalf("rows = %+v, want one untouched", rows)
	}

	e.Traces = exporter
	deliver(t, e)
	if len(exporter.spans()) != 1 {
		t.Errorf("spans = %d once a collector is configured, want the waiting job span", len(exporter.spans()))
	}
}

func TestAJobMadeWithoutTracingSendsNothing(t *testing.T) {
	e := newEngine(t)
	exporter := &recordingExporter{}
	e.Traces = exporter
	job := newJob(t, e, "api")
	if _, err := e.Store.Cancel(t.Context(), job.ID, "ana"); err != nil {
		t.Fatal(err)
	}
	deliver(t, e)
	if exporter.calls != 0 || len(traceRows(t, e, job.ID)) != 0 {
		t.Errorf("an untraced job exported %d times", exporter.calls)
	}
}

func TestATraceRowForARunThatIsGoneIsDropped(t *testing.T) {
	db := databasetest.OpenSQLite(t)
	runStore := runstore.New(db)
	store := jobstore.New(db, runStore)
	exporter := &recordingExporter{}
	e := New(Options{
		Store: store, Runs: runStore, Snapshots: factory.NewStore(db, store), Traces: exporter,
		Factory:    &factory.Factory{Pipelines: map[string]factory.Pipeline{"default": testPipeline()}},
		RunTimeout: time.Hour, Handle: "jidoka-bot",
	})
	e.Store.SetTracing(true)
	job := newJob(t, e, "api")
	request := assignRun(t, e)
	if err := e.Complete(t.Context(), request.RunID, runnerv1.Completion{State: string(runs.Failed), Error: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := databasetest.SQL(db).ExecContext(t.Context(), `DELETE FROM runs WHERE id=?`, request.RunID); err != nil {
		t.Fatal(err)
	}

	deliver(t, e)

	for _, row := range traceRows(t, e, job.ID) {
		if row.DeliveredAt == nil {
			t.Errorf("row %s is still waiting", row.Key)
		}
	}
	for _, span := range exporter.spans() {
		if span.Name == "run" {
			t.Error("a run that is gone was exported")
		}
	}
}
