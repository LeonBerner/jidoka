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

type SpanExporter interface {
	Export(ctx context.Context, spans []traces.Span) error
}

// withTraceParents names a step's span by its position in the pipeline, where
// the runner reports the step's result too.
func withTraceParents(job jobstore.Job, runID string, steps []runnerv1.Step) {
	trace, err := traces.ParseTraceID(job.TraceID)
	if err != nil {
		return
	}
	for position := range steps {
		steps[position].TraceParent = traces.TraceParent(trace, trace.StepSpan(runID, position))
	}
}

// sendTrace makes the span IDs from the trace and the spans' places in it, so a
// row that is sent twice sends the same spans.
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
