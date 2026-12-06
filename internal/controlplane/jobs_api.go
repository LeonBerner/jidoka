package controlplane

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/sources"
)

// jobAPI serves jidoka.v1.JobService.
type jobAPI struct{ server *Server }

func (a jobAPI) CreateJob(ctx context.Context, request *connect.Request[jidokav1.CreateJobRequest]) (*connect.Response[jidokav1.CreateJobResponse], error) {
	s, msg := a.server, request.Msg
	caller, _ := principalFromContext(ctx)
	if _, reserved := msg.Inputs["repo"]; reserved {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(`%w: inputs must not include "repo"; use repository`, sources.ErrInvalidRequest))
	}
	var ticket jobstore.Ticket
	var created bool
	var err error
	switch work := msg.Work.(type) {
	case *jidokav1.CreateJobRequest_IssueNumber:
		ticket, created, err = s.intake.Assign(ctx, sources.AssignRequest{
			Key:         msg.Key,
			Repo:        msg.Repository,
			BaseBranch:  msg.BaseBranch,
			Pipeline:    msg.Pipeline,
			IssueNumber: int(work.IssueNumber),
			Title:       msg.Title,
			Inputs:      msg.Inputs,
			Harness:     msg.Harness,
			Model:       msg.Model,
			RunsOn:      msg.RunsOn,
		}, caller.Name)
	case *jidokav1.CreateJobRequest_Prompt:
		vars := make(map[string]string, len(msg.Inputs)+1)
		for name, value := range msg.Inputs {
			vars[name] = value
		}
		vars["repo"] = msg.Repository
		ticket, created, err = s.intake.Run(ctx, sources.RunRequest{
			Key:        msg.Key,
			Pipeline:   msg.Pipeline,
			BaseBranch: msg.BaseBranch,
			Vars:       vars,
			Prompt:     work.Prompt,
			Title:      msg.Title,
			Harness:    msg.Harness,
			Model:      msg.Model,
			RunsOn:     msg.RunsOn,
			Origin:     requestOrigin(request.Header()),
		}, caller.Name)
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%w: send either prompt or issue_number", sources.ErrInvalidRequest))
	}
	if err != nil {
		return nil, apiError(err)
	}
	if created {
		s.auditAPI(ctx, request, "job.started", ticket.ID)
	}
	job, err := s.jobFor(ctx, ticket)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.CreateJobResponse{Job: job, Created: created}), nil
}

// requestOrigin is web for a call signed in with the web app's session cookie,
// and api for one that sends its token in the Authorization header.
func requestOrigin(header http.Header) string {
	if strings.HasPrefix(header.Get("Authorization"), "Bearer ") {
		return jobstore.OriginAPI
	}
	return jobstore.OriginWeb
}

func (a jobAPI) ListJobs(ctx context.Context, request *connect.Request[jidokav1.ListJobsRequest]) (*connect.Response[jidokav1.ListJobsResponse], error) {
	s, msg := a.server, request.Msg
	filter := jobstore.TicketFilter{Repo: msg.Repository, Source: msg.Source}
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
		if value < 0 || value > jobstore.MaxTicketLimit {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s must be from 1 to %d, or 0 for the default", field, jobstore.MaxTicketLimit))
		}
	}
	if msg.Offset < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("offset must not be negative"))
	}
	var page jobstore.TicketPage
	var err error
	if msg.View == jidokav1.JobListView_JOB_LIST_VIEW_BOARD {
		doneLimit := int(msg.DoneLimit)
		if doneLimit == 0 {
			doneLimit = jobstore.DefaultBoardDoneLimit
		}
		page, err = s.store.ListBoardTickets(ctx, filter, doneLimit)
	} else {
		filter.Limit, filter.Offset = int(msg.Limit), int(msg.Offset)
		page, err = s.store.ListTicketsPage(ctx, filter)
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
	for _, ticket := range page.Tickets {
		response.Jobs = append(response.Jobs, s.jobMessage(ticket, jobStateOf(ticket, running[ticket.ID]), effectiveRunsOnFrom(loaded, ticket)))
	}
	return connect.NewResponse(response), nil
}

func (a jobAPI) GetJob(ctx context.Context, request *connect.Request[jidokav1.GetJobRequest]) (*connect.Response[jidokav1.GetJobResponse], error) {
	s := a.server
	id := request.Msg.GetJobId()
	ticket, err := s.store.Ticket(ctx, id)
	if err != nil {
		return nil, apiError(err)
	}
	entries, err := s.store.Entries(ctx, id)
	if err != nil {
		return nil, apiError(err)
	}
	history, err := s.runs.ForJob(ctx, id)
	if err != nil {
		return nil, apiError(err)
	}
	figures, err := s.store.TicketFigures(ctx, id)
	if err != nil {
		return nil, apiError(err)
	}
	children, err := s.childJobViews(ctx, id, mcpJobState)
	if err != nil {
		return nil, apiError(err)
	}
	loaded := s.factoryForJob(ctx, ticket, history)
	response := &jidokav1.GetJobResponse{
		Job:      s.jobMessage(ticket, jobStateOf(ticket, anyRunning(history)), effectiveRunsOnFrom(loaded, ticket)),
		Figures:  figuresMessage(figures),
		Steps:    pipelineSteps(presetStepsFrom(loaded, ticket.Agent, ticket.Harness, ticket.Model)),
		Children: childJobMessages(children),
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
	if len(history) > 0 && history[len(history)-1].Status == runs.Queued {
		runners, err := s.fleet.Runners(ctx)
		if err != nil {
			return nil, apiError(err)
		}
		response.WaitingForHarnesses, response.WaitingForLabels = waitingForFrom(loaded, s.onlineRunners(runners), ticket.Agent, ticket.Harness, ticket.Model, ticket.RunsOn)
	}
	return connect.NewResponse(response), nil
}

func (a jobAPI) CancelJob(ctx context.Context, request *connect.Request[jidokav1.CancelJobRequest]) (*connect.Response[jidokav1.CancelJobResponse], error) {
	s := a.server
	caller, _ := principalFromContext(ctx)
	ticket, err := s.store.Cancel(ctx, request.Msg.GetJobId(), caller.Name)
	if err != nil {
		return nil, apiError(err)
	}
	s.auditAPI(ctx, request, "job.cancelled", ticket.ID)
	job, err := s.jobFor(ctx, ticket)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.CancelJobResponse{Job: job}), nil
}

func (a jobAPI) RerunJob(ctx context.Context, request *connect.Request[jidokav1.RerunJobRequest]) (*connect.Response[jidokav1.RerunJobResponse], error) {
	s := a.server
	caller, _ := principalFromContext(ctx)
	ticket, err := s.rerunJob(ctx, request.Msg.GetJobId(), caller.Name, strings.TrimSpace(request.Msg.GetFromStep()))
	if err != nil {
		return nil, apiError(err)
	}
	s.auditAPI(ctx, request, "job.rerun", ticket.ID)
	job, err := s.jobFor(ctx, ticket)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.RerunJobResponse{Job: job}), nil
}

func (a jobAPI) ApproveGate(ctx context.Context, request *connect.Request[jidokav1.ApproveGateRequest]) (*connect.Response[jidokav1.ApproveGateResponse], error) {
	s := a.server
	caller, _ := principalFromContext(ctx)
	ticket, err := s.approveGate(ctx, request.Msg.GetJobId(), caller.Name, normalizeGateReason(request.Msg.GetReason()))
	if err != nil {
		return nil, apiError(err)
	}
	s.auditAPI(ctx, request, "gate.approved", ticket.ID)
	job, err := s.jobFor(ctx, ticket)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.ApproveGateResponse{Job: job}), nil
}

func (a jobAPI) DenyGate(ctx context.Context, request *connect.Request[jidokav1.DenyGateRequest]) (*connect.Response[jidokav1.DenyGateResponse], error) {
	s := a.server
	caller, _ := principalFromContext(ctx)
	ticket, err := s.denyGate(ctx, request.Msg.GetJobId(), caller.Name, normalizeGateReason(request.Msg.GetReason()))
	if err != nil {
		return nil, apiError(err)
	}
	s.auditAPI(ctx, request, "gate.denied", ticket.ID)
	job, err := s.jobFor(ctx, ticket)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.DenyGateResponse{Job: job}), nil
}

func (a jobAPI) DeleteJob(ctx context.Context, request *connect.Request[jidokav1.DeleteJobRequest]) (*connect.Response[jidokav1.DeleteJobResponse], error) {
	s := a.server
	id := request.Msg.GetJobId()
	if err := s.store.DeleteTicket(ctx, id); err != nil {
		return nil, apiError(err)
	}
	s.auditAPI(ctx, request, "job.deleted", id)
	return connect.NewResponse(&jidokav1.DeleteJobResponse{}), nil
}

// auditAPI records what the caller did to a job, an automation, a member, an
// invite or a token.
func (s *Server) auditAPI(ctx context.Context, request connect.AnyRequest, action, target string, extra ...slog.Attr) {
	caller, _ := principalFromContext(ctx)
	id := caller.TokenID
	if caller.UserID != "" {
		id = caller.UserID
	}
	s.audit(callRequest(ctx, request), action, id, caller.Name, target, "succeeded", append([]slog.Attr{slog.Bool("api", true)}, extra...)...)
}

// callRequest is the HTTP request a Connect call stands for, with what the
// session, cookie and audit helpers read from one: its address, headers and
// context. A Connect handler is not given the request itself.
func callRequest(ctx context.Context, request connect.AnyRequest) *http.Request {
	r := (&http.Request{Method: request.HTTPMethod(), RemoteAddr: request.Peer().Addr, Header: request.Header()}).WithContext(ctx)
	if viaTLS, _ := ctx.Value(viaTLSKey{}).(bool); viaTLS {
		r.TLS = &tls.ConnectionState{}
	}
	return r
}

// rerunJob history a job that ended again, from its first step, or from fromStep
// when the latest run saved a checkpoint to resume from.
func (s *Server) rerunJob(ctx context.Context, id, by, fromStep string) (jobstore.Ticket, error) {
	if fromStep == "" {
		return s.store.Rerun(ctx, id, by)
	}
	existing, err := s.store.Ticket(ctx, id)
	if err != nil {
		return jobstore.Ticket{}, err
	}
	if existing.State == jobs.Working || existing.State == jobs.Waiting {
		return jobstore.Ticket{}, jobs.ErrStillWorking
	}
	if loaded := s.state().factory; loaded != nil {
		if preset, ok := loaded.Preset(existing.Agent); ok {
			resumeIdx := presetStepIndex(preset, fromStep)
			if resumeIdx < 0 {
				return jobstore.Ticket{}, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("step %q is not in pipeline %q", fromStep, existing.Agent))
			}
			checkoutIdx := presetStepIndex(preset, "checkout")
			if resumeIdx == 0 || (checkoutIdx >= 0 && resumeIdx <= checkoutIdx) {
				return jobstore.Ticket{}, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("cannot resume from step %q; use a full rerun instead", fromStep))
			}
			_, cp, err := s.store.LatestCheckpoint(ctx, id)
			if err != nil {
				return jobstore.Ticket{}, err
			}
			if cp.FailedStep != "" {
				if failedIdx := presetStepIndex(preset, cp.FailedStep); failedIdx >= 0 && resumeIdx > failedIdx {
					return jobstore.Ticket{}, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("cannot resume from step %q after failed step %q", fromStep, cp.FailedStep))
				}
			}
		}
	}
	return s.store.RerunFromStep(ctx, id, by, fromStep)
}

// jobFor is the API's job for a ticket the caller just changed.
func (s *Server) jobFor(ctx context.Context, ticket jobstore.Ticket) (*jidokav1.Job, error) {
	history, err := s.runs.ForJob(ctx, ticket.ID)
	if err != nil {
		return nil, err
	}
	return s.jobMessage(ticket, jobStateOf(ticket, anyRunning(history)), effectiveRunsOnFrom(s.factoryForJob(ctx, ticket, history), ticket)), nil
}

func anyRunning(history []runstore.Run) bool {
	for _, run := range history {
		if run.Status == runs.Running {
			return true
		}
	}
	return false
}

func (s *Server) jobMessage(ticket jobstore.Ticket, state jidokav1.JobState, runsOn []string) *jidokav1.Job {
	job := &jidokav1.Job{
		Id:         ticket.ID,
		Title:      ticket.Title,
		State:      state,
		Repository: ticket.Repo,
		BaseBranch: ticket.BaseBranch,
		Pipeline:   ticket.Agent,
		Harness:    ticket.Harness,
		Model:      ticket.Model,
		Inputs:     ticket.Vars,
		RunsOn:     runsOn,
		Source:     ticket.Origin,
		SourceUrl:  ticket.SourceURL,
		CreatedBy:  ticket.CreatedBy,
		CreatedAt:  timestamp(ticket.CreatedAt),
		UpdatedAt:  timestamp(ticket.UpdatedAt),
		ParentId:   ticket.ParentTicketID,
	}
	if gate := ticket.Gate; gate != nil {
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
	if ticket.PRNumber > 0 {
		job.PullRequest = &jidokav1.PullRequest{
			Number:         int32(ticket.PRNumber),
			State:          pullRequestStates.value(ticket.PRState, jidokav1.PullRequestState_PULL_REQUEST_STATE_UNSPECIFIED),
			StateChangedAt: timestampPointer(ticket.PRStateAt),
			Url:            s.state().forges.PRURL(ticket.Repo, ticket.PRNumber),
			WaitsForChecks: isWaitingForCI(ticket),
		}
	}
	if ticket.MergeGateDecision != "" || ticket.MergeGateRisk != "" || ticket.MergeGateReason != "" {
		job.MergeGate = &jidokav1.MergeGate{
			Decision: mergeDecisions.value(strings.ToLower(strings.TrimSpace(ticket.MergeGateDecision)), jidokav1.MergeDecision_MERGE_DECISION_UNSPECIFIED),
			Risk:     mergeRisks.value(strings.ToLower(strings.TrimSpace(ticket.MergeGateRisk)), jidokav1.MergeRisk_MERGE_RISK_UNSPECIFIED),
			Reason:   ticket.MergeGateReason,
		}
	}
	return job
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
	}
	if report := run.Report; report != nil {
		message.Report = &jidokav1.RunReport{Outcome: report.Outcome, Summary: report.Summary, FailedStep: report.FailedStep}
	}
	for _, stage := range run.Stages {
		message.Steps = append(message.Steps, &jidokav1.StepResult{
			Name:        stage.Name,
			Kind:        stepKinds.value(stage.Kind, jidokav1.StepKind_STEP_KIND_UNSPECIFIED),
			State:       stepState(stage.State),
			Resumed:     stage.Outcome == runnerv1.StageOutcomeResumed,
			Tokens:      stage.Tokens,
			CostUsd:     stage.Cost,
			CostUnknown: stage.CostUnknown,
			Duration:    millis(stage.DurationMillis),
			Error:       stage.Error,
			Agents:      agentRefs(stage.Agents),
		})
	}
	return message
}

// millis is a duration in milliseconds as the contract sends it. Zero is unset.
func millis(milliseconds int64) *durationpb.Duration {
	if milliseconds <= 0 {
		return nil
	}
	return durationpb.New(time.Duration(milliseconds) * time.Millisecond)
}

func figuresMessage(figures jobstore.Figures) *jidokav1.JobFigures {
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

func childJobMessages(children []childJobView) []*jidokav1.ChildJob {
	var message []*jidokav1.ChildJob
	for _, child := range children {
		state, waitsForChecks := jobStateFromMCP(child.State)
		converted := &jidokav1.ChildJob{
			Id:             child.ID,
			Pipeline:       child.Pipeline,
			State:          state,
			WaitsForChecks: waitsForChecks,
			Title:          child.Title,
			Runner:         child.Runner,
			TriggerOrigin:  child.TriggerOrigin,
			Summary:        child.Summary,
			GateStep:       child.GateStep,
			GateMessage:    child.GateMessage,
		}
		for _, step := range child.Steps {
			converted.Steps = append(converted.Steps, &jidokav1.ChildStep{Name: step.Name, State: stepState(step.State), Duration: millis(step.DurationMillis), Error: step.Error})
		}
		message = append(message, converted)
	}
	return message
}
