package controlplane

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/insights"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/sources"
)

type jobAPI struct{ server *Server }

func (a jobAPI) CreateJob(ctx context.Context, request *connect.Request[jidokav1.CreateJobRequest]) (*connect.Response[jidokav1.CreateJobResponse], error) {
	s, msg := a.server, request.Msg
	caller, _ := principalFromContext(ctx)
	if _, reserved := msg.Inputs["repo"]; reserved {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(`%w: inputs must not include "repo"; use repository`, sources.ErrInvalidRequest))
	}
	actsFor, err := s.actsFor(ctx)
	if err != nil {
		return nil, apiError(err)
	}
	var record jobstore.Job
	var created bool
	switch work := msg.Work.(type) {
	case *jidokav1.CreateJobRequest_IssueNumber:
		record, created, err = s.intake.Assign(ctx, sources.AssignRequest{
			Key:         msg.Key,
			Repo:        msg.Repository,
			BaseBranch:  msg.BaseBranch,
			Pipeline:    msg.Pipeline,
			IssueNumber: int(work.IssueNumber),
			Title:       msg.Title,
			Inputs:      msg.Inputs,
			Override:    overrideOf(msg),
			RunsOn:      msg.RunsOn,
			ActsFor:     actsFor,
		}, caller.Name)
	case *jidokav1.CreateJobRequest_Prompt:
		vars := make(map[string]string, len(msg.Inputs)+1)
		for name, value := range msg.Inputs {
			vars[name] = value
		}
		vars["repo"] = msg.Repository
		record, created, err = s.intake.Run(ctx, sources.RunRequest{
			Key:        msg.Key,
			Pipeline:   msg.Pipeline,
			BaseBranch: msg.BaseBranch,
			Vars:       vars,
			Prompt:     work.Prompt,
			Title:      msg.Title,
			Override:   overrideOf(msg),
			RunsOn:     msg.RunsOn,
			Origin:     requestOrigin(ctx, request.Header()),
			ActsFor:    actsFor,
		}, caller.Name)
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%w: send either prompt or issue_number", sources.ErrInvalidRequest))
	}
	if err != nil {
		return nil, apiError(err)
	}
	if created {
		s.auditAPI(ctx, request, "job.started", record.ID)
	} else if _, err := s.readableJob(ctx, record.ID); err != nil {
		// The key is another job's, which may be in another repository.
		return nil, err
	}
	job, err := s.jobFor(ctx, record)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.CreateJobResponse{Job: job, Created: created}), nil
}

// requestOrigin is mcp for a call from the MCP endpoint, web for a call signed
// in with the web app's session cookie, and api for one that sends its token in
// the Authorization header.
func requestOrigin(ctx context.Context, header http.Header) string {
	if viaMCP, _ := ctx.Value(mcpCallKey{}).(bool); viaMCP {
		return jobstore.OriginMCP
	}
	if strings.HasPrefix(header.Get("Authorization"), "Bearer ") {
		return jobstore.OriginAPI
	}
	return jobstore.OriginWeb
}

func (a jobAPI) ListJobs(ctx context.Context, request *connect.Request[jidokav1.ListJobsRequest]) (*connect.Response[jidokav1.ListJobsResponse], error) {
	s, msg := a.server, request.Msg
	filter := jobstore.JobFilter{Repo: msg.Repository, Source: msg.Source}
	for _, state := range msg.States {
		name, ok := jobStates.name(state)
		if !ok {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("states: %s is not a job state", state))
		}
		filter.States = append(filter.States, string(name))
	}
	if msg.Sort == jidokav1.JobSort_JOB_SORT_UPDATED {
		filter.Sort = "updated"
	}
	for field, value := range map[string]int32{"limit": msg.Limit, "done_limit": msg.DoneLimit} {
		if value < 0 || value > jobstore.MaxJobLimit {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s must be from 1 to %d, or 0 for the default", field, jobstore.MaxJobLimit))
		}
	}
	if msg.Offset < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("offset must not be negative"))
	}
	readable, err := s.readableJobRepos(ctx, msg.Repository)
	if err != nil {
		return nil, apiError(err)
	}
	var page jobstore.JobPage
	if msg.View == jidokav1.JobListView_JOB_LIST_VIEW_BOARD {
		doneLimit := int(msg.DoneLimit)
		if doneLimit == 0 {
			doneLimit = jobstore.DefaultBoardDoneLimit
		}
		page, err = s.store.ListBoardJobs(ctx, filter, readable, doneLimit)
	} else {
		filter.Limit, filter.Offset = int(msg.Limit), int(msg.Offset)
		page, err = s.store.ListJobsPage(ctx, filter, readable)
	}
	if err != nil {
		return nil, apiError(err)
	}
	running, err := s.runs.RunningJobIDs(ctx)
	if err != nil {
		return nil, apiError(err)
	}
	loaded := s.state().factory
	response := &jidokav1.ListJobsResponse{
		Total:   int32(page.Total),
		Limit:   int32(page.Limit),
		Offset:  int32(page.Offset),
		HasMore: page.HasMore,
		Counts: &jidokav1.JobCounts{
			Queued:      int32(page.Counts.Queued),
			Running:     int32(page.Counts.Running),
			Waiting:     int32(page.Counts.Waiting),
			Done:        int32(page.Counts.Done),
			Failed:      int32(page.Counts.Failed),
			NeedsPerson: int32(page.Counts.NeedsPerson),
			Cancelled:   int32(page.Counts.Cancelled),
		},
		Sources: page.Sources,
	}
	if page.DoneTotal != nil {
		response.DoneTotal = new(int32(*page.DoneTotal))
	}
	if page.DoneLimit != nil {
		response.DoneLimit = new(int32(*page.DoneLimit))
	}
	members, err := s.mergers(ctx, page.Jobs...)
	if err != nil {
		return nil, apiError(err)
	}
	for _, record := range page.Jobs {
		response.Jobs = append(response.Jobs, s.jobMessage(record, jobStateOf(record.State, running[record.ID]), effectiveRunsOnFrom(loaded, record), members))
	}
	return connect.NewResponse(response), nil
}

func (a jobAPI) GetJob(ctx context.Context, request *connect.Request[jidokav1.GetJobRequest]) (*connect.Response[jidokav1.GetJobResponse], error) {
	s := a.server
	id := request.Msg.GetJobId()
	record, err := s.readableJob(ctx, id)
	if err != nil {
		return nil, err
	}
	entries, err := s.store.Entries(ctx, id)
	if err != nil {
		return nil, apiError(err)
	}
	history, err := s.runs.ForJob(ctx, id)
	if err != nil {
		return nil, apiError(err)
	}
	figures, err := s.insights.JobFigures(ctx, id)
	if err != nil {
		return nil, apiError(err)
	}
	children, err := s.childJobs(ctx, id)
	if err != nil {
		return nil, apiError(err)
	}
	deliveries, err := s.store.Deliveries(ctx, id)
	if err != nil {
		return nil, apiError(err)
	}
	members, err := s.mergers(ctx, record)
	if err != nil {
		return nil, apiError(err)
	}
	loaded := s.factoryForJob(ctx, record, history)
	response := &jidokav1.GetJobResponse{
		Job:      s.jobMessage(record, jobStateOf(record.State, anyRunning(history)), effectiveRunsOnFrom(loaded, record), members),
		Figures:  figuresMessage(figures),
		Steps:    pipelineSteps(pipelineStepsFrom(loaded, record.Agent, record.Override)),
		Children: children,
		Hold:     holdOf(record, entries),
	}
	for _, entry := range entries {
		response.History = append(response.History, &jidokav1.HistoryEntry{
			Id:            entry.ID,
			Kind:          historyKinds.value(entry.Kind, jidokav1.HistoryKind_HISTORY_KIND_UNSPECIFIED),
			Author:        entry.Author,
			Body:          entry.Body,
			CreatedAt:     timestamp(entry.CreatedAt),
			ConsumedByRun: entry.ConsumedByRun,
		})
	}
	for _, run := range history {
		response.Runs = append(response.Runs, runMessage(run))
	}
	for _, delivery := range deliveries {
		if message := deliveryMessage(delivery); message != nil {
			response.Deliveries = append(response.Deliveries, message)
		}
	}
	if response.Job.State == jidokav1.JobState_JOB_STATE_QUEUED {
		wait, err := s.engine.Wait(ctx, record)
		if err != nil {
			return nil, apiError(err)
		}
		response.Wait = queueWait(wait)
	}
	return connect.NewResponse(response), nil
}

func queueWait(wait engine.Wait) *jidokav1.QueueWait {
	message := &jidokav1.QueueWait{FailsAt: timestampPointer(wait.FailsAt)}
	for _, reason := range wait.Reasons {
		sent := &jidokav1.WaitReason{}
		switch reason := reason.(type) {
		case engine.NoRunnerOnline:
			sent.Reason = &jidokav1.WaitReason_NoRunnerOnline{NoRunnerOnline: &jidokav1.NoRunnerOnline{}}
		case engine.RunnerLacks:
			sent.Reason = &jidokav1.WaitReason_RunnerLacks{RunnerLacks: &jidokav1.RunnerLacks{Harnesses: reason.Harnesses, Labels: reason.Labels, Isolation: neededIsolation(reason.Isolation)}}
		case engine.ProjectCap:
			sent.Reason = &jidokav1.WaitReason_ProjectCap{ProjectCap: &jidokav1.ProjectCap{Repository: reason.Repo, Cap: int32(reason.Cap), Held: int32(reason.Held)}}
		case engine.RunnersBusy:
			sent.Reason = &jidokav1.WaitReason_RunnersBusy{RunnersBusy: &jidokav1.RunnersBusy{Runners: reason.Runners}}
		case engine.RetryBackoff:
			sent.Reason = &jidokav1.WaitReason_RetryBackoff{RetryBackoff: &jidokav1.RetryBackoff{RetryAt: timestamp(reason.At)}}
		case engine.UsageLimit:
			sent.Reason = &jidokav1.WaitReason_UsageLimit{UsageLimit: &jidokav1.UsageLimit{Harness: reason.Harness, RetryAt: timestamp(reason.At)}}
		case engine.CandidateUnread:
			sent.Reason = &jidokav1.WaitReason_CandidateUnread{CandidateUnread: &jidokav1.CandidateUnread{}}
		}
		message.Reasons = append(message.Reasons, sent)
	}
	return message
}

func (a jobAPI) CancelJob(ctx context.Context, request *connect.Request[jidokav1.CancelJobRequest]) (*connect.Response[jidokav1.CancelJobResponse], error) {
	s := a.server
	caller, _ := principalFromContext(ctx)
	if _, err := s.readableJob(ctx, request.Msg.GetJobId()); err != nil {
		return nil, err
	}
	record, err := s.orchestrator.Cancel(ctx, request.Msg.GetJobId(), caller.Name)
	if err != nil {
		return nil, lookupError("job", request.Msg.GetJobId(), err)
	}
	s.auditAPI(ctx, request, "job.cancelled", record.ID)
	job, err := s.jobFor(ctx, record)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.CancelJobResponse{Job: job}), nil
}

func (a jobAPI) RerunJob(ctx context.Context, request *connect.Request[jidokav1.RerunJobRequest]) (*connect.Response[jidokav1.RerunJobResponse], error) {
	s := a.server
	caller, _ := principalFromContext(ctx)
	actsFor, err := s.actsFor(ctx)
	if err != nil {
		return nil, apiError(err)
	}
	var budget *runnerv1.Budget
	if given := request.Msg.GetBudget(); given != nil {
		budget = &runnerv1.Budget{Tokens: given.Tokens, USD: given.Usd}
		if err := budget.Validate(); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("budget: %w", err))
		}
	}
	record, err := s.rerunJob(ctx, request.Msg.GetJobId(), caller.Name, actsFor, strings.TrimSpace(request.Msg.GetFromStep()), request.Msg.GetAllowHeldPush(), budget)
	if err != nil {
		return nil, lookupError("job", request.Msg.GetJobId(), err)
	}
	s.auditAPI(ctx, request, "job.rerun", record.ID)
	if request.Msg.GetAllowHeldPush() {
		s.auditAPI(ctx, request, "job.push_allowed", record.ID, slog.String("step", strings.TrimSpace(request.Msg.GetFromStep())))
	}
	job, err := s.jobFor(ctx, record)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.RerunJobResponse{Job: job}), nil
}

func (a jobAPI) ReplyJob(ctx context.Context, request *connect.Request[jidokav1.ReplyJobRequest]) (*connect.Response[jidokav1.ReplyJobResponse], error) {
	s := a.server
	caller, _ := principalFromContext(ctx)
	actsFor, err := s.actsFor(ctx)
	if err != nil {
		return nil, apiError(err)
	}
	record, err := s.replyJob(ctx, request.Msg.GetJobId(), caller.Name, actsFor, request.Msg.GetMessage())
	if err != nil {
		return nil, lookupError("job", request.Msg.GetJobId(), err)
	}
	s.auditAPI(ctx, request, "job.replied", record.ID)
	job, err := s.jobFor(ctx, record)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.ReplyJobResponse{Job: job}), nil
}

func (a jobAPI) ApproveGate(ctx context.Context, request *connect.Request[jidokav1.ApproveGateRequest]) (*connect.Response[jidokav1.ApproveGateResponse], error) {
	s := a.server
	caller, _ := principalFromContext(ctx)
	actsFor, err := s.actsFor(ctx)
	if err != nil {
		return nil, apiError(err)
	}
	record, err := s.approveGate(ctx, request.Msg.GetJobId(), caller.Name, actsFor, normalizeGateReason(request.Msg.GetReason()))
	if err != nil {
		return nil, lookupError("job", request.Msg.GetJobId(), err)
	}
	s.auditAPI(ctx, request, "gate.approved", record.ID)
	job, err := s.jobFor(ctx, record)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.ApproveGateResponse{Job: job}), nil
}

func (a jobAPI) DenyGate(ctx context.Context, request *connect.Request[jidokav1.DenyGateRequest]) (*connect.Response[jidokav1.DenyGateResponse], error) {
	s := a.server
	caller, _ := principalFromContext(ctx)
	actsFor, err := s.actsFor(ctx)
	if err != nil {
		return nil, apiError(err)
	}
	record, err := s.denyGate(ctx, request.Msg.GetJobId(), caller.Name, actsFor, normalizeGateReason(request.Msg.GetReason()))
	if err != nil {
		return nil, lookupError("job", request.Msg.GetJobId(), err)
	}
	s.auditAPI(ctx, request, "gate.denied", record.ID)
	job, err := s.jobFor(ctx, record)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.DenyGateResponse{Job: job}), nil
}

func (a jobAPI) DeleteJob(ctx context.Context, request *connect.Request[jidokav1.DeleteJobRequest]) (*connect.Response[jidokav1.DeleteJobResponse], error) {
	s := a.server
	id := request.Msg.GetJobId()
	if err := s.store.DeleteJob(ctx, id); err != nil {
		return nil, lookupError("job", id, err)
	}
	s.auditAPI(ctx, request, "job.deleted", id)
	return connect.NewResponse(&jidokav1.DeleteJobResponse{}), nil
}

func (s *Server) auditAPI(ctx context.Context, request connect.AnyRequest, action, target string, extra ...slog.Attr) {
	caller, _ := principalFromContext(ctx)
	id := caller.TokenID
	if caller.UserID != "" {
		id = caller.UserID
	}
	s.audit(callRequest(ctx, request), action, id, caller.Name, target, "succeeded", append([]slog.Attr{slog.Bool("api", true), slog.String("method", caller.AuthMethod)}, extra...)...)
}

// A Connect handler is not given the HTTP request itself. callRequest stands
// in for it with what the session, cookie and audit helpers read: its address,
// headers and context.
func callRequest(ctx context.Context, request connect.AnyRequest) *http.Request {
	r := (&http.Request{Method: request.HTTPMethod(), RemoteAddr: request.Peer().Addr, Header: request.Header()}).WithContext(ctx)
	if viaTLS, _ := ctx.Value(viaTLSKey{}).(bool); viaTLS {
		r.TLS = &tls.ConnectionState{}
	}
	return r
}

// The job runs from its first step, or from fromStep when the latest run saved
// a checkpoint to resume from.
func (s *Server) rerunJob(ctx context.Context, id, by string, actsFor jobs.ActsFor, fromStep string, allowHeldPush bool, budget *runnerv1.Budget) (jobstore.Job, error) {
	if fromStep == "" && allowHeldPush {
		return jobstore.Job{}, connect.NewError(connect.CodeInvalidArgument, errors.New("allow_held_push needs from_step, the step that held the push"))
	}
	existing, err := s.writableJob(ctx, id, actsFor, "run a job again")
	if err != nil {
		return jobstore.Job{}, err
	}
	if fromStep == "" {
		return s.orchestrator.Signal(ctx, id, orchestrator.Rerun{By: by, ActsFor: actsFor, Budget: budget})
	}
	if existing.State == jobs.Working || existing.State == jobs.Waiting {
		return jobstore.Job{}, jobs.ErrStillWorking
	}
	if loaded := s.state().factory; loaded != nil {
		if pipeline, ok := loaded.Pipeline(existing.Agent); ok {
			resumeIdx := pipelineStepIndex(pipeline, fromStep)
			if resumeIdx < 0 {
				return jobstore.Job{}, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("step %q is not in pipeline %q", fromStep, existing.Agent))
			}
			checkoutIdx := pipelineStepIndex(pipeline, "checkout")
			if resumeIdx == 0 || (checkoutIdx >= 0 && resumeIdx <= checkoutIdx) {
				return jobstore.Job{}, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("cannot resume from step %q; use a full rerun instead", fromStep))
			}
			_, cp, err := s.store.LatestCheckpoint(ctx, id)
			if err != nil {
				return jobstore.Job{}, err
			}
			if cp.FailedStep != "" {
				if failedIdx := pipelineStepIndex(pipeline, cp.FailedStep); failedIdx >= 0 && resumeIdx > failedIdx {
					return jobstore.Job{}, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("cannot resume from step %q after failed step %q", fromStep, cp.FailedStep))
				}
			}
		}
	}
	return s.orchestrator.Signal(ctx, id, orchestrator.Rerun{By: by, ActsFor: actsFor, FromStep: fromStep, AllowHeldPush: allowHeldPush, Budget: budget})
}

// maxReplyBytes is a few paragraphs, a small part of the log a run reads
// (jobstore.MaxLogBytes).
const maxReplyBytes = 4 << 10

// An eval job replays another, so a note from a person would spoil the
// comparison.
func (s *Server) replyJob(ctx context.Context, id, by string, actsFor jobs.ActsFor, message string) (jobstore.Job, error) {
	message = strings.TrimSpace(message)
	switch {
	case message == "":
		return jobstore.Job{}, connect.NewError(connect.CodeInvalidArgument, errors.New("a reply needs a message"))
	case len(message) > maxReplyBytes:
		return jobstore.Job{}, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("a reply is at most %d bytes, and this one is %d", maxReplyBytes, len(message)))
	}
	existing, err := s.writableJob(ctx, id, actsFor, "take a reply to a job")
	if err != nil {
		return jobstore.Job{}, err
	}
	if existing.Eval {
		return jobstore.Job{}, connect.NewError(connect.CodeFailedPrecondition, errors.New("an eval job replays another job, so it takes no reply"))
	}
	return s.orchestrator.Signal(ctx, id, orchestrator.Reply{By: by, ActsFor: actsFor, Comments: []jobs.Comment{{Body: message}}})
}

func (s *Server) jobFor(ctx context.Context, record jobstore.Job) (*jidokav1.Job, error) {
	history, err := s.runs.ForJob(ctx, record.ID)
	if err != nil {
		return nil, err
	}
	members, err := s.mergers(ctx, record)
	if err != nil {
		return nil, err
	}
	return s.jobMessage(record, jobStateOf(record.State, anyRunning(history)), effectiveRunsOnFrom(s.factoryForJob(ctx, record, history), record), members), nil
}

func anyRunning(history []runstore.Run) bool {
	for _, run := range history {
		if run.Status == runs.Running {
			return true
		}
	}
	return false
}

// members names the team members by ID, as mergers does, to say who merged the
// pull request.
func (s *Server) jobMessage(record jobstore.Job, state jidokav1.JobState, runsOn []string, members map[string]string) *jidokav1.Job {
	job := &jidokav1.Job{
		Id:         record.ID,
		Title:      record.Title,
		State:      state,
		Repository: record.Repo,
		BaseBranch: record.BaseBranch,
		Pipeline:   record.Agent,
		Harness:    record.Harness,
		Model:      record.Model,
		Effort:     record.Effort,
		Advisor:    record.Advisor,
		Inputs:     record.Vars,
		RunsOn:     runsOn,
		Source:     record.Origin,
		SourceUrl:  record.SourceURL,
		CreatedBy:  record.CreatedBy,
		CreatedAt:  timestamp(record.CreatedAt),
		UpdatedAt:  timestamp(record.UpdatedAt),
		ParentId:   record.ParentJobID,
	}
	if gate := record.Gate; gate != nil {
		job.Gate = &jidokav1.Gate{
			Step:         gate.Step,
			Message:      gate.Message,
			Details:      gate.Details,
			WaitingSince: timestampPointer(gate.WaitingSince),
			TimeoutAt:    timestampPointer(gate.TimeoutAt),
			DecidedBy:    gate.DecidedBy,
			DecidedAt:    timestampPointer(gate.DecidedAt),
			Decision:     gateDecisions.value(gate.Decision, jidokav1.GateDecision_GATE_DECISION_UNSPECIFIED),
			Reason:       gate.Reason,
		}
	}
	if record.PRNumber > 0 {
		job.PullRequest = &jidokav1.PullRequest{
			Number:         int32(record.PRNumber),
			State:          pullRequestStates.value(record.PRState, jidokav1.PullRequestState_PULL_REQUEST_STATE_UNSPECIFIED),
			StateChangedAt: timestampPointer(record.PRStateAt),
			Url:            s.state().forges.PRURL(record.Repo, record.PRNumber),
			WaitsForChecks: isWaitingForCI(record),
			MergedBy:       mergedBy(record.Job, members),
		}
	}
	if record.MergeGateDecision != "" || record.MergeGateRisk != "" || record.MergeGateReason != "" {
		job.MergeGate = &jidokav1.MergeGate{
			Decision: mergeDecisions.value(strings.ToLower(strings.TrimSpace(record.MergeGateDecision)), jidokav1.MergeDecision_MERGE_DECISION_UNSPECIFIED),
			Risk:     mergeRisks.value(strings.ToLower(strings.TrimSpace(record.MergeGateRisk)), jidokav1.MergeRisk_MERGE_RISK_UNSPECIFIED),
			Reason:   record.MergeGateReason,
		}
	}
	if held := record.PushHeld; held != nil {
		job.HeldPush = &jidokav1.HeldPush{Step: held.Step, Findings: held.Findings}
	}
	if over := record.OverBudget; over != nil {
		job.OverBudget = &jidokav1.OverBudget{Scope: over.Scope, Unit: over.Unit, Limit: over.Limit, Spent: over.Spent, Step: over.Step}
	}
	if budget := record.Budget; budget != nil {
		job.Budget = &jidokav1.Budget{Tokens: budget.Tokens, Usd: budget.USD}
	}
	return job
}

// mergedBy is who merged the job's pull request, as PullRequest.merged_by
// says: "jidoka", the team member who merged it as members names them, or
// empty when Jidoka cannot tell.
func mergedBy(job jobs.Job, members map[string]string) string {
	switch job.MergedBy {
	case jobs.MergedByJidoka:
		return "jidoka"
	case jobs.MergedByPerson:
		return members[job.MergedByUser]
	}
	return ""
}

// mergers reads the team only when a member merged one of the pull requests
// from Jidoka.
func (s *Server) mergers(ctx context.Context, records ...jobstore.Job) (map[string]string, error) {
	if !slices.ContainsFunc(records, func(record jobstore.Job) bool { return record.MergedByUser != "" }) {
		return nil, nil
	}
	users, err := s.identity.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	return memberNames(users), nil
}

// memberNames names each team member by ID as the API names them: their
// GitHub login, or their email when they have none. Both are read now, so a
// member who changed theirs shows the one they have.
func memberNames(users []identity.User) map[string]string {
	names := make(map[string]string, len(users))
	for _, user := range users {
		name := user.GitHubLogin()
		if name == "" {
			name = user.Email
		}
		names[user.ID] = name
	}
	return names
}

// A JSON-encoded ship.Watch with an empty or absent hold means Jidoka will
// merge once checks pass, rather than hold the pull request for a person.
func isWaitingForCI(job jobstore.Job) bool {
	if job.State != jobs.PRReady {
		return false
	}
	raw := strings.TrimSpace(job.Shipping)
	if raw == "" || raw[0] != '{' {
		return false
	}
	var watch struct {
		Hold string `json:"hold"`
	}
	if err := json.Unmarshal([]byte(raw), &watch); err != nil {
		return false
	}
	return watch.Hold == ""
}

func runMessage(run runstore.Run) *jidokav1.Run {
	message := &jidokav1.Run{
		Id:              run.ID,
		State:           runStates.value(run.Status, jidokav1.RunState_RUN_STATE_UNSPECIFIED),
		Harness:         run.Harness,
		Runner:          run.Runner,
		Tokens:          run.Tokens,
		CostUsd:         run.Cost,
		HasPatch:        run.Patch,
		HasCheckpoint:   run.Checkpoint,
		FailedStep:      run.FailedStep,
		ResumeFromStep:  run.ResumeFromStep,
		CancelRequested: run.CancelRequested,
		StartedAt:       timestampPointer(run.StartedAt),
		EndedAt:         timestampPointer(run.EndedAt),
		HeadSha:         run.Head,
		HomeRepository:  run.Home.Repo,
		HomeSha:         run.Home.SHA,
	}
	if report := run.Report; report != nil {
		message.Report = &jidokav1.RunReport{Outcome: report.Outcome, Summary: report.Summary, FailedStep: report.FailedStep}
	}
	if route := run.Route; route != nil {
		message.Route = &jidokav1.RunRoute{Playbook: route.Playbook, PlaybookTitle: route.PlaybookTitle, Reason: route.Reason, Checks: route.Checks, Invalid: route.Invalid}
		for _, principle := range route.Principles {
			message.Route.Principles = append(message.Route.Principles, &jidokav1.RoutePrinciple{Name: principle.Name, Title: principle.Title})
		}
	}
	for _, stage := range run.Stages {
		message.Steps = append(message.Steps, &jidokav1.StepResult{
			Name:          stage.Name,
			Kind:          stepKinds.value(stage.Kind, jidokav1.StepKind_STEP_KIND_UNSPECIFIED),
			State:         stepState(stage.State),
			Resumed:       stage.Outcome == runnerv1.StageOutcomeResumed,
			Tokens:        stage.Tokens,
			CostUsd:       stage.Cost,
			CostUnknown:   stage.CostUnknown,
			Duration:      millis(stage.DurationMillis),
			Error:         stage.Error,
			Agents:        agentRefs(stage.Agents),
			ContextTokens: runnerv1.ContextTokens(stage.Agents),
			Repeats:       toolRepeats(stage.Agents),
		})
	}
	return message
}

// toolRepeats are the repeats of a step's agents, at most
// runnerv1.MaxToolRepeats of each, as the runner's report is untrusted.
func toolRepeats(agents []runnerv1.Agent) []*jidokav1.ToolRepeat {
	var repeats []*jidokav1.ToolRepeat
	for _, agent := range agents {
		for _, repeat := range agent.Repeats[:min(len(agent.Repeats), runnerv1.MaxToolRepeats)] {
			repeats = append(repeats, &jidokav1.ToolRepeat{Tool: repeat.Name, Count: int32(min(max(repeat.Count, 0), math.MaxInt32)), Failed: repeat.Failed})
		}
	}
	return repeats
}

// Zero is unset.
func millis(milliseconds int64) *durationpb.Duration {
	if milliseconds <= 0 {
		return nil
	}
	return durationpb.New(time.Duration(milliseconds) * time.Millisecond)
}

func figuresMessage(figures insights.Figures) *jidokav1.JobFigures {
	message := &jidokav1.JobFigures{
		FeedbackRounds: int32(figures.FeedbackRounds),
		Tokens:         figures.Tokens,
		CostUsd:        figures.Cost,
		Elapsed:        durationpb.New(figures.Elapsed),
		Merged:         figures.Merged,
	}
	if figures.HumanCommits != nil {
		message.HumanCommits = new(int32(*figures.HumanCommits))
	}
	return message
}

func pipelineSteps(steps []stepView) []*jidokav1.PipelineStep {
	message := make([]*jidokav1.PipelineStep, 0, len(steps))
	for _, step := range steps {
		message = append(message, &jidokav1.PipelineStep{Name: step.Name, Agents: agentRefs(step.Agents)})
	}
	return message
}

// deliveryMessage gives nil for a row that arrived. A row with a delivery time
// and an error was dropped as permanent.
func deliveryMessage(d jobstore.Delivery) *jidokav1.Delivery {
	givenUp := d.DeliveredAt != nil && d.LastError != ""
	if d.DeliveredAt != nil && !givenUp {
		return nil
	}
	message := &jidokav1.Delivery{
		Kind:      d.Kind,
		Attempts:  int32(d.Attempts),
		LastError: d.LastError,
		CreatedAt: timestamp(d.CreatedAt),
		GivenUp:   givenUp,
	}
	if !givenUp {
		message.NextAttemptAt = timestamp(d.NextAttemptAt)
	}
	return message
}
