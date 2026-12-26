package controlplane

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/apicall"
	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/insights"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
	"github.com/LeonBerner/tsune/internal/sources"
)

// A run carries up to 4 MiB of agents/, prompts/ and scripts/, and a StartEval
// request carries a whole factory.
const maxEvalRequestBytes = 8 << 20

type evalAPI struct {
	role     Role
	current  *current
	callers  apicall.Callers
	store    *jobstore.Store
	insights *insights.Insights
	engine   *engine.Engine
	intake   *sources.Intake
	auditLog *apicall.AuditLog
}

func (a evalAPI) StartEval(ctx context.Context, request *connect.Request[tsunev1.StartEvalRequest]) (*connect.Response[tsunev1.StartEvalResponse], error) {
	caller, _ := apicall.CallerFrom(ctx)
	ids := make([]string, 0, len(request.Msg.JobIds))
	for _, id := range request.Msg.JobIds {
		ids = append(ids, strings.TrimSpace(id))
	}
	files, invalid := request.Msg.FactoryFiles, connect.CodeInvalidArgument
	if request.Msg.CandidateOnDisk {
		var err error
		if files, err = a.candidateOnDisk(request.Msg); err != nil {
			return nil, err
		}
		invalid = connect.CodeFailedPrecondition
	}
	candidate, err := a.engine.Candidate(files)
	if err != nil {
		return nil, connect.NewError(invalid, fmt.Errorf("the candidate factory is not valid: %w", err))
	}
	actsFor, err := a.callers.ActsFor(ctx)
	if err != nil {
		return nil, apicall.Error(err)
	}
	eval := sources.EvalRequest{
		Hash: candidate.Hash, Snapshot: candidate.Snapshot, Factory: candidate.Factory, JobIDs: ids,
		Count: int(request.Msg.Count), Trials: int(request.Msg.Trials), By: caller.Name, ActsFor: actsFor,
	}
	if len(ids) == 0 {
		eval.Touched = factory.Touched(a.current.Settings().Factory, candidate.Factory)
	}
	pairs, err := a.intake.StartEval(ctx, eval)
	switch {
	case errors.Is(err, sources.ErrInvalidEval):
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, sources.ErrNothingToReplay):
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	case err != nil:
		return nil, apicall.Error(err)
	}
	a.auditLog.Succeeded(ctx, request, "eval.started", candidate.Hash, slog.Int("jobs", len(pairs)))
	response := &tsunev1.StartEvalResponse{Eval: candidate.Hash}
	for _, pair := range pairs {
		response.Jobs = append(response.Jobs, &tsunev1.EvalPair{OriginalJobId: pair.Original, EvalJobId: pair.Eval, Trial: int32(pair.Trial)})
	}
	return connect.NewResponse(response), nil
}

func (a evalAPI) candidateOnDisk(request *tsunev1.StartEvalRequest) (map[string]string, error) {
	if len(request.FactoryFiles) > 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("send factory_files or set candidate_on_disk, not both"))
	}
	if a.role != RoleAll {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the control plane runs as separate processes, which apply factory changes only when they restart: restart them to apply the factory directory's changes"))
	}
	state := a.current.state.Load()
	if state.config.Path() == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the control plane was not started from a configuration file, so it has no factory directory to try"))
	}
	directory, err := state.config.Server.FactoryFolder()
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	onDisk, err := factory.ReadLayers(factory.Shipped(), directory)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the factory directory cannot be read: %w", err))
	}
	if maps.Equal(onDisk.Sources, state.live.Factory.Sources) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the factory directory has not changed since the control plane loaded it"))
	}
	return onDisk.Sources, nil
}

func (a evalAPI) GetEval(ctx context.Context, request *connect.Request[tsunev1.GetEvalRequest]) (*connect.Response[tsunev1.GetEvalResponse], error) {
	name := strings.TrimSpace(request.Msg.Eval)
	readable, err := a.callers.ReadableJobRepos(ctx, "")
	if err != nil {
		return nil, apicall.Error(err)
	}
	report, err := a.insights.Eval(ctx, name, readable)
	if err != nil {
		return nil, apicall.Error(err)
	}
	if len(report.Rows) == 0 {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("there is no eval %q", name))
	}
	running, err := a.store.RunningJobIDs(ctx)
	if err != nil {
		return nil, apicall.Error(err)
	}
	outcome := func(job insights.EvalJob) *tsunev1.EvalOutcome {
		message := &tsunev1.EvalOutcome{
			JobId: job.JobID, Tokens: job.Tokens, Cost: job.Cost, MergeGateAllows: job.MergeGateAllows, RunTime: durationOrNil(job.RunTime),
			Holdout: evalHoldouts[job.Holdout],
		}
		if job.State != "" {
			message.State = jobStateOf(job.State, running[job.JobID])
		}
		if change := job.Change; change != nil {
			message.Change = &tsunev1.EvalChange{BaseSha: change.BaseSHA, Files: int64(change.Files), Additions: int64(change.Additions), Deletions: int64(change.Deletions)}
		}
		return message
	}
	response := &tsunev1.GetEvalResponse{Eval: evalMessage(report)}
	for _, row := range report.Rows {
		response.Rows = append(response.Rows, &tsunev1.EvalComparison{Original: outcome(row.Original), Eval: outcome(row.Eval), Trial: int32(row.Trial)})
	}
	return connect.NewResponse(response), nil
}

func (a evalAPI) ListEvals(ctx context.Context, _ *connect.Request[tsunev1.ListEvalsRequest]) (*connect.Response[tsunev1.ListEvalsResponse], error) {
	readable, err := a.callers.ReadableJobRepos(ctx, "")
	if err != nil {
		return nil, apicall.Error(err)
	}
	reports, err := a.insights.Evals(ctx, readable)
	if err != nil {
		return nil, apicall.Error(err)
	}
	response := &tsunev1.ListEvalsResponse{Evals: make([]*tsunev1.Eval, 0, len(reports))}
	for _, report := range reports {
		response.Evals = append(response.Evals, evalMessage(report))
	}
	return connect.NewResponse(response), nil
}

const maxComparedEvals = 20

func (a evalAPI) CompareEvals(ctx context.Context, request *connect.Request[tsunev1.CompareEvalsRequest]) (*connect.Response[tsunev1.CompareEvalsResponse], error) {
	names := make([]string, 0, len(request.Msg.Evals))
	for _, name := range request.Msg.Evals {
		name = strings.TrimSpace(name)
		if slices.Contains(names, name) {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("the eval %q is named twice", name))
		}
		names = append(names, name)
	}
	if len(names) < 2 || len(names) > maxComparedEvals {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("name 2 to %d evals to compare", maxComparedEvals))
	}
	readable, err := a.callers.ReadableJobRepos(ctx, "")
	if err != nil {
		return nil, apicall.Error(err)
	}
	compared, err := a.insights.CompareEvals(ctx, names, readable)
	if errors.Is(err, insights.ErrNoEval) {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	if err != nil {
		return nil, apicall.Error(err)
	}
	response := &tsunev1.CompareEvalsResponse{JobIds: compared.JobIDs}
	for _, summary := range compared.Evals {
		message := &tsunev1.EvalSummary{
			Name: summary.Hash, SpendPerJob: summary.SpendPerJob, CostPerAllowedJob: summary.CostPerAllowedJob,
			MedianRunTime: durationOrNil(summary.MedianRunTime), HoldoutJobIds: summary.HoldoutJobs,
		}
		for _, trial := range summary.Trials {
			message.Trials = append(message.Trials, &tsunev1.EvalTrial{
				Trial: int32(trial.Trial), Jobs: int32(trial.Jobs), Ended: int32(trial.Ended),
				Succeeded: int32(trial.Succeeded), MergeGateAllows: int32(trial.MergeGateAllows),
				HoldoutPassed: int32(trial.HoldoutPassed), HoldoutCounted: int32(trial.HoldoutCounted),
			})
		}
		response.Evals = append(response.Evals, message)
	}
	for _, verdict := range compared.Verdicts {
		response.Verdicts = append(response.Verdicts, &tsunev1.EvalVerdict{A: verdict.A, B: verdict.B, Better: verdict.Better, JudgedBy: evalJudges[verdict.By]})
	}
	return connect.NewResponse(response), nil
}

var (
	evalHoldouts = map[insights.Holdout]tsunev1.EvalHoldout{
		insights.HoldoutNone:   tsunev1.EvalHoldout_EVAL_HOLDOUT_UNSPECIFIED,
		insights.HoldoutPassed: tsunev1.EvalHoldout_EVAL_HOLDOUT_PASSED,
		insights.HoldoutFailed: tsunev1.EvalHoldout_EVAL_HOLDOUT_FAILED,
	}
	evalJudges = map[insights.Judged]tsunev1.EvalJudgedBy{
		insights.JudgedByMergeGate: tsunev1.EvalJudgedBy_EVAL_JUDGED_BY_MERGE_GATE,
		insights.JudgedByHoldout:   tsunev1.EvalJudgedBy_EVAL_JUDGED_BY_HOLDOUT,
	}
)

func evalMessage(report insights.EvalReport) *tsunev1.Eval {
	totals := func(side insights.EvalTotals) *tsunev1.EvalTotals {
		return &tsunev1.EvalTotals{
			Jobs: int32(side.Jobs), Succeeded: int32(side.Succeeded), MergeGateAllows: int32(side.MergeGateAllows),
			MedianRunTime: durationOrNil(side.MedianRunTime), SpendPerJob: side.SpendPerJob,
			HoldoutPassed: int32(side.HoldoutPassed), HoldoutCounted: int32(side.HoldoutCounted),
		}
	}
	return &tsunev1.Eval{
		Name: report.Hash, StartedAt: timestamppb.New(report.StartedAt), StartedBy: report.StartedBy,
		Jobs: int32(len(report.Rows)), Ended: int32(report.Ended),
		Live: totals(report.Live), Candidate: totals(report.Candidate),
	}
}

func durationOrNil(length *time.Duration) *durationpb.Duration {
	if length == nil {
		return nil
	}
	return durationpb.New(*length)
}
