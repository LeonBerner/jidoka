package controlplane

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/insights"
	"github.com/LeonBerner/jidoka/internal/sources"
)

// maxEvalRequestBytes caps a StartEval request, which carries a whole factory.
// A run carries agents/, prompts/ and scripts/ up to 4 MiB together, so the
// whole factory gets twice that.
const maxEvalRequestBytes = 8 << 20

// evalAPI serves jidoka.v1.EvalService.
type evalAPI struct{ server *Server }

func (a evalAPI) StartEval(ctx context.Context, request *connect.Request[jidokav1.StartEvalRequest]) (*connect.Response[jidokav1.StartEvalResponse], error) {
	s := a.server
	caller, _ := principalFromContext(ctx)
	ids := make([]string, 0, len(request.Msg.JobIds))
	for _, id := range request.Msg.JobIds {
		ids = append(ids, strings.TrimSpace(id))
	}
	candidate, err := s.engine.Candidate(request.Msg.FactoryFiles)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("the candidate factory is not valid: %w", err))
	}
	pairs, err := s.intake.StartEval(ctx, sources.EvalRequest{Hash: candidate.Hash, Snapshot: candidate.Snapshot, Factory: candidate.Factory, JobIDs: ids, By: caller.Name})
	if errors.Is(err, sources.ErrInvalidEval) {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err != nil {
		return nil, apiError(err)
	}
	s.auditAPI(ctx, request, "eval.started", candidate.Hash, slog.Int("jobs", len(pairs)))
	response := &jidokav1.StartEvalResponse{Eval: candidate.Hash}
	for _, pair := range pairs {
		response.Jobs = append(response.Jobs, &jidokav1.EvalPair{OriginalJobId: pair.Original, EvalJobId: pair.Eval})
	}
	return connect.NewResponse(response), nil
}

func (a evalAPI) GetEval(ctx context.Context, request *connect.Request[jidokav1.GetEvalRequest]) (*connect.Response[jidokav1.GetEvalResponse], error) {
	s := a.server
	name := strings.TrimSpace(request.Msg.Eval)
	report, err := s.insights.Eval(ctx, name)
	if err != nil {
		return nil, apiError(err)
	}
	if len(report.Rows) == 0 {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("there is no eval %q", name))
	}
	running, err := s.runs.RunningJobIDs(ctx)
	if err != nil {
		return nil, apiError(err)
	}
	outcome := func(job insights.EvalJob) *jidokav1.EvalOutcome {
		message := &jidokav1.EvalOutcome{JobId: job.JobID, Tokens: job.Tokens, Cost: job.Cost}
		if job.State != "" {
			message.State = jobStateOf(job.State, running[job.JobID])
		}
		if change := job.Change; change != nil {
			message.Change = &jidokav1.EvalChange{BaseSha: change.BaseSHA, Files: int64(change.Files), Additions: int64(change.Additions), Deletions: int64(change.Deletions)}
		}
		return message
	}
	response := &jidokav1.GetEvalResponse{Eval: report.Hash}
	for _, row := range report.Rows {
		response.Rows = append(response.Rows, &jidokav1.EvalComparison{Original: outcome(row.Original), Eval: outcome(row.Eval)})
	}
	return connect.NewResponse(response), nil
}
