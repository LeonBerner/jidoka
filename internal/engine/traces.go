package engine

import (
	"context"
	"errors"
	"fmt"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/traces"
)

// SpanExporter sends spans to a collector. Without one, no trace is sent and its rows wait.
type SpanExporter interface {
	Export(ctx context.Context, spans []traces.Span) error
}

// withTraceParents gives each step of a traced job's run the traceparent of its span, so a tool
// that traces itself joins the job's trace. The span of a step is named by its position in the
// pipeline. The runner reports the step's result at that position too, and the runs store keeps
// it there. A job with no trace ID gets none.
func withTraceParents(job jobstore.Job, runID string, steps []runnerv1.Step) {
	trace, err := traces.ParseTraceID(job.TraceID)
	if err != nil {
		return
	}
	for position := range steps {
		steps[position].TraceParent = traces.TraceParent(trace, trace.StepSpan(runID, position))
	}
}

// sendTrace builds the spans a trace row owes from what the jobs store and the runs store hold
// now, and exports them. The span IDs come from the trace and the spans' places in it. So a row
// that is sent twice, after a crash between the export and its mark, sends the same spans.
func (e *Engine) sendTrace(ctx context.Context, row jobstore.Delivery) error {
	var message jobstore.TraceMessage
	if err := row.Decode(&message); err != nil {
		return fmt.Errorf("%w: %w", traces.ErrPermanent, err)
	}
	trace, err := traces.ParseTraceID(message.TraceID)
	if err != nil {
		return fmt.Errorf("%w: %w", traces.ErrPermanent, err)
	}
	var spans []traces.Span
	if message.Run == "" {
		spans, err = e.jobSpans(ctx, trace, row.JobID, message)
	} else {
		spans, err = e.runSpans(ctx, trace, message.Run)
	}
	if err != nil {
		return err
	}
	return e.Traces.Export(ctx, spans)
}

func (e *Engine) jobSpans(ctx context.Context, trace traces.TraceID, jobID string, message jobstore.TraceMessage) ([]traces.Span, error) {
	job, err := e.Store.Job(ctx, jobID)
	if errors.Is(err, jobstore.ErrNotFound) {
		return nil, fmt.Errorf("%w: %w", traces.ErrPermanent, err)
	}
	if err != nil {
		return nil, err
	}
	return []traces.Span{traces.JobSpan(trace, traces.JobFacts{
		ID: job.ID, Repo: job.Repo, Pipeline: job.Agent, Origin: job.Origin,
		State: string(message.State), Created: job.CreatedAt, Ended: message.At,
	})}, nil
}

func (e *Engine) runSpans(ctx context.Context, trace traces.TraceID, runID string) ([]traces.Span, error) {
	run, err := e.Runs.Get(ctx, runID)
	if errors.Is(err, runstore.ErrNotFound) {
		return nil, fmt.Errorf("%w: %w", traces.ErrPermanent, err)
	}
	if err != nil {
		return nil, err
	}
	stages, err := e.Runs.Stages(ctx, runID)
	if err != nil {
		return nil, err
	}
	facts := traces.RunFacts{ID: run.ID, State: string(run.Status), Stages: stages}
	if run.StartedAt != nil {
		facts.Started = *run.StartedAt
	}
	facts.Ended = facts.Started
	if run.EndedAt != nil {
		facts.Ended = *run.EndedAt
	}
	return traces.RunSpans(trace, facts), nil
}
