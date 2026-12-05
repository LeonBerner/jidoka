package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/sources"
	"github.com/LeonBerner/jidoka/internal/tickets"
	"github.com/LeonBerner/jidoka/internal/triggers"
)

const maxGateReasonBytes = 1024

var errGateUnresumable = errors.New("gate cannot be resumed")

func (s *Server) writeTicket(w http.ResponseWriter, _ *http.Request, status int, ticket tickets.Ticket) {
	writeJSON(w, status, s.linkPR(ticket))
}

// linkPR sets the ticket's pull request link from its repository's forge.
func (s *Server) linkPR(ticket tickets.Ticket) tickets.Ticket {
	ticket.PRURL = s.state().forges.PRURL(ticket.Repo, ticket.PRNumber)
	return ticket
}

// linkPRs sets every ticket's pull request link.
func (s *Server) linkPRs(list []tickets.Ticket) {
	forges := s.state().forges
	for i := range list {
		list[i].PRURL = forges.PRURL(list[i].Repo, list[i].PRNumber)
	}
}

func writeTicketError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sources.ErrInvalidRequest), errors.Is(err, tickets.ErrNoCheckpoint), errors.Is(err, tickets.ErrInvalidResumeStep):
		writeError(w, http.StatusBadRequest, err)
	case errors.Is(err, tickets.ErrNotFound):
		writeError(w, http.StatusNotFound, err)
	case errors.Is(err, tickets.ErrTicketEnded), errors.Is(err, tickets.ErrStillWorking), errors.Is(err, tickets.ErrNotWaiting), errors.Is(err, errGateUnresumable):
		writeError(w, http.StatusConflict, err)
	default:
		writeError(w, http.StatusInternalServerError, err)
	}
}

// childStepView is one step in a triggered child job's current/latest pipeline.
type childStepView struct {
	Name           string `json:"name"`
	State          string `json:"state"`
	DurationMillis int64  `json:"duration_millis,omitempty"`
	Error          string `json:"error,omitempty"`
}

// childJobView is one direct child job triggered by a parent job.
type childJobView struct {
	ID            string          `json:"id"`
	Pipeline      string          `json:"pipeline"`
	Preset        string          `json:"preset"`
	State         string          `json:"state"`
	Title         string          `json:"title"`
	Runner        string          `json:"runner,omitempty"`
	TriggerOrigin string          `json:"trigger_origin,omitempty"`
	Summary       string          `json:"summary,omitempty"`
	GateStep      string          `json:"gate_step,omitempty"`
	GateMessage   string          `json:"gate_message,omitempty"`
	Steps         []childStepView `json:"steps,omitempty"`
}

func childTriggerOrigin(child tickets.Ticket, requestKey string) string {
	if rest, ok := strings.CutPrefix(requestKey, "trigger:"); ok {
		if _, step, ok := strings.Cut(rest, ":"); ok && step != "" {
			return step
		}
	}
	if strings.HasPrefix(requestKey, "on_merge:") || child.MergeSHA != "" {
		return "on_merge"
	}
	return ""
}

func buildChildSteps(preset []stepView, child tickets.Ticket, runs []tickets.Run, started []string, state string) []childStepView {
	if len(runs) == 0 {
		if len(preset) == 0 {
			return nil
		}
		steps := make([]childStepView, 0, len(preset))
		for _, step := range preset {
			steps = append(steps, childStepView{Name: step.Name, State: "pending"})
		}
		return steps
	}

	// Stitch gate-resumed runs into the latest logical execution.
	start := len(runs) - 1
	for start > 0 && runs[start].ResumeFromStep != "" && runs[start-1].Status == tickets.RunWaiting {
		start--
	}
	group := runs[start:]

	order := make([]string, 0)
	seen := make(map[string]childStepView)
	put := func(step childStepView) {
		if _, ok := seen[step.Name]; !ok {
			order = append(order, step.Name)
		}
		seen[step.Name] = step
	}

	for idx, run := range group {
		isContinuation := idx > 0 && run.ResumeFromStep != ""
		isLast := idx == len(group)-1
		going := run.Status == tickets.RunRunning || run.Status == tickets.RunQueued
		if isContinuation {
			for name, existing := range seen {
				if existing.State == runnerv1.StageWaiting {
					existing.State = tickets.GateDecisionApproved
					seen[name] = existing
				}
			}
		}

		if len(run.Stages) > 0 {
			for _, stage := range run.Stages {
				if isContinuation {
					if stage.Name == "checkout" && seen["checkout"].State == "succeeded" {
						continue
					}
					if stage.State == runnerv1.StageSkipped && stage.Outcome == runnerv1.StageOutcomeResumed {
						continue
					}
					if stage.State == runnerv1.StageSkipped {
						if prev, ok := seen[stage.Name]; ok && (prev.State == "succeeded" || prev.State == tickets.GateDecisionApproved) {
							continue
						}
					}
				}
				put(childStepView{
					Name:           stage.Name,
					State:          stage.State,
					DurationMillis: stage.DurationMillis,
					Error:          stage.Error,
				})
			}
		} else if isLast && len(started) > 0 {
			for sIdx, name := range started {
				if isContinuation && name == "checkout" && seen["checkout"].State == "succeeded" {
					continue
				}
				stepState := "unknown"
				if going {
					if sIdx == len(started)-1 {
						stepState = "running"
					} else {
						stepState = "succeeded"
					}
				}
				put(childStepView{Name: name, State: stepState})
			}
		}

		if isContinuation && isLast && going && len(run.Stages) == 0 {
			for name, existing := range seen {
				if existing.State == runnerv1.StageSkipped {
					existing.State = "pending"
					seen[name] = existing
				}
			}
		}
	}

	latestRun := group[len(group)-1]
	going := latestRun.Status == tickets.RunRunning || latestRun.Status == tickets.RunQueued
	resumingAfterGate := child.State == tickets.StateWorking && child.Gate != nil && child.Gate.Decision == tickets.GateDecisionApproved

	gateResolved := false
	for _, name := range order {
		existing := seen[name]
		if existing.State == runnerv1.StageWaiting {
			if child.State == tickets.StateWaiting {
				gateResolved = true
				continue
			}
			switch {
			case child.Gate != nil && child.Gate.Decision == tickets.GateDecisionApproved:
				existing.State = tickets.GateDecisionApproved
				if resumingAfterGate {
					gateResolved = true
				}
			case child.Gate != nil && child.Gate.Decision == tickets.GateDecisionDenied:
				existing.State = tickets.GateDecisionDenied
			case child.Gate != nil && child.Gate.Decision == tickets.GateDecisionTimedOut:
				existing.State = tickets.GateDecisionTimedOut
			default:
				existing.State = "cancelled"
			}
			seen[name] = existing
		} else if gateResolved && existing.State == runnerv1.StageSkipped {
			existing.State = "pending"
			seen[name] = existing
		}
	}

	if state == mcpJobNeedsYou {
		if mergeStep, ok := seen["merge"]; ok && mergeStep.State == "succeeded" {
			mergeStep.State = "held"
			seen["merge"] = mergeStep
		}
	}

	planned := make(map[string]bool, len(preset))
	for _, step := range preset {
		planned[step.Name] = true
	}
	allInPreset := true
	for _, name := range order {
		if !planned[name] {
			allInPreset = false
			break
		}
	}

	if len(preset) == 0 || (len(order) > 0 && !allInPreset) {
		steps := make([]childStepView, 0, len(order))
		for _, name := range order {
			steps = append(steps, seen[name])
		}
		return steps
	}

	unreached := runnerv1.StageSkipped
	if going || child.State == tickets.StateWaiting || resumingAfterGate {
		unreached = "pending"
	}
	steps := make([]childStepView, 0, len(preset))
	for _, step := range preset {
		if existing, ok := seen[step.Name]; ok {
			steps = append(steps, existing)
		} else {
			steps = append(steps, childStepView{Name: step.Name, State: unreached})
		}
	}
	return steps
}

func (s *Server) childJobViews(ctx context.Context, parentID string, stateOf func(tickets.Ticket, []tickets.Run) string) ([]childJobView, error) {
	children, err := s.store.ChildTickets(ctx, parentID)
	if err != nil {
		return nil, err
	}
	if len(children) == 0 {
		return nil, nil
	}
	views := make([]childJobView, 0, len(children))
	for _, child := range children {
		runs, err := s.store.Runs(ctx, child.ID)
		if err != nil {
			return nil, err
		}
		state := stateOf(child, runs)
		requestKey, err := s.store.RequestKey(ctx, child.ID)
		if err != nil {
			return nil, err
		}
		var runnerName, summary, gateStep, gateMessage string
		var startedSteps []string
		if len(runs) > 0 {
			latestRun := &runs[len(runs)-1]
			runnerName = latestRun.Runner
			if latestRun.Report != nil {
				summary = strings.TrimSpace(latestRun.Report.Summary)
			}
			if len(latestRun.Stages) == 0 && (latestRun.Status == tickets.RunRunning || latestRun.Status == tickets.RunQueued) {
				startedSteps, err = s.store.RunStartedSteps(ctx, latestRun.ID)
				if err != nil {
					return nil, err
				}
			}
		}
		if summary == "" && (child.State == tickets.StateFailed || child.State == tickets.StateCancelled) {
			msg, err := s.store.LatestMessage(ctx, child.ID)
			if err != nil {
				return nil, err
			}
			summary = strings.TrimSpace(msg)
		}
		if child.State == tickets.StateWaiting && child.Gate != nil {
			gateStep = child.Gate.Step
			gateMessage = strings.TrimSpace(child.Gate.Message)
		}
		views = append(views, childJobView{
			ID:            child.ID,
			Pipeline:      child.Agent,
			Preset:        child.Agent,
			State:         state,
			Title:         child.Title,
			Runner:        runnerName,
			TriggerOrigin: childTriggerOrigin(child, requestKey),
			Summary:       summary,
			GateStep:      gateStep,
			GateMessage:   gateMessage,
			Steps:         buildChildSteps(s.presetStepsForJob(ctx, child, runs), child, runs, startedSteps, state),
		})
	}
	return views, nil
}

func effectiveRunsOnFrom(loaded *factory.Factory, ticket tickets.Ticket) []string {
	if len(ticket.RunsOn) > 0 {
		return ticket.RunsOn
	}
	if loaded == nil {
		return nil
	}
	preset, ok := loaded.Preset(ticket.Agent)
	if !ok {
		return nil
	}
	return engine.EffectiveRunsOn(preset, ticket.RunsOn)
}

// factoryForJob returns the factory that governs a job. While one of its runs
// is queued or running, that is the factory the run was queued with, so a
// reload does not change the pipeline drawn for it. Otherwise it is the
// server's current factory.
func (s *Server) factoryForJob(ctx context.Context, ticket tickets.Ticket, runs []tickets.Run) *factory.Factory {
	if s.engine != nil && ticket.State == tickets.StateWorking && len(runs) > 0 {
		if last := runs[len(runs)-1]; last.Status == tickets.RunQueued || last.Status == tickets.RunRunning {
			return s.engine.FactoryForRun(ctx, last)
		}
	}
	return s.state().factory
}

// presetStepsForJob lists the steps of a preset, in order, with the agents
// each runs, so the UI can draw a job's pipeline before its first run starts.
// A preset that is gone has none.
func (s *Server) presetStepsForJob(ctx context.Context, ticket tickets.Ticket, runs []tickets.Run) []stepView {
	return presetStepsFrom(s.factoryForJob(ctx, ticket, runs), ticket.Agent, ticket.Harness, ticket.Model)
}

func presetStepsFrom(loaded *factory.Factory, name, harnessName, model string) []stepView {
	if loaded == nil {
		return []stepView{}
	}
	preset, ok := loaded.Preset(name)
	if !ok {
		return []stepView{}
	}
	return stepViews(loaded, preset.WithOverride(harnessName, model))
}

func presetStepIndex(preset factory.Preset, name string) int {
	for index, step := range preset.Steps {
		if step.Name == name {
			return index
		}
	}
	return -1
}

func normalizeGateReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if !utf8.ValidString(reason) {
		reason = strings.TrimSpace(strings.ToValidUTF8(reason, ""))
	}
	reason = strings.ReplaceAll(reason, "\x00", "")
	return strings.TrimSpace(truncateUTF8(reason, maxGateReasonBytes))
}

func (s *Server) approveGate(ctx context.Context, id, by, reason string) (tickets.Ticket, error) {
	existing, err := s.store.Ticket(ctx, id)
	if err != nil {
		return tickets.Ticket{}, err
	}
	if existing.State != tickets.StateWaiting {
		return tickets.Ticket{}, tickets.ErrNotWaiting
	}
	gateStep := ""
	if existing.Gate != nil {
		gateStep = existing.Gate.Step
	}
	if gateStep == "" {
		return tickets.Ticket{}, fmt.Errorf("%w: ticket %q has no active gate step", errGateUnresumable, existing.ID)
	}
	loaded := s.state().factory
	if loaded == nil {
		return tickets.Ticket{}, fmt.Errorf("%w: pipeline %q is no longer in the factory; cancel this job instead", errGateUnresumable, existing.Agent)
	}
	preset, ok := loaded.Preset(existing.Agent)
	if !ok {
		return tickets.Ticket{}, fmt.Errorf("%w: pipeline %q is no longer in the factory; cancel this job instead", errGateUnresumable, existing.Agent)
	}
	gateIdx := presetStepIndex(preset, gateStep)
	if gateIdx < 0 {
		return tickets.Ticket{}, fmt.Errorf("%w: gate step %q is no longer in pipeline %q; cancel this job instead", errGateUnresumable, gateStep, existing.Agent)
	}
	if preset.Steps[gateIdx].Gate == nil {
		return tickets.Ticket{}, fmt.Errorf("%w: step %q in pipeline %q is no longer a gate; cancel this job instead", errGateUnresumable, gateStep, existing.Agent)
	}
	if gateIdx+1 >= len(preset.Steps) {
		return tickets.Ticket{}, fmt.Errorf("%w: gate step %q has no following step in pipeline %q; cancel this job instead", errGateUnresumable, gateStep, existing.Agent)
	}
	nextStep := preset.Steps[gateIdx+1].Name
	ticket, err := s.store.ApproveGate(ctx, id, by, reason, nextStep)
	if err != nil {
		return tickets.Ticket{}, err
	}
	return ticket, nil
}

func (s *Server) denyGate(ctx context.Context, id, by, reason string) (tickets.Ticket, error) {
	ticket, err := s.store.DenyGate(ctx, id, by, reason)
	if err != nil {
		return tickets.Ticket{}, err
	}
	return ticket, nil
}

func (s *Server) ledger(w http.ResponseWriter, r *http.Request, _ string) {
	var since time.Time
	if value := r.URL.Query().Get("since"); value != "" {
		parsed, err := time.Parse(time.RFC3339, value)
		if err != nil {
			writeError(w, http.StatusBadRequest, errors.New("since must be an RFC 3339 time"))
			return
		}
		since = parsed
	}
	ledger, err := s.store.Ledger(r.Context(), r.URL.Query().Get("repo"), since)
	if err != nil {
		writeTicketError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ledger)
}

// usageDays is how far back the usage charts on Home look.
const usageDays = 14

func (s *Server) usage(w http.ResponseWriter, r *http.Request, _ string) {
	usage, err := s.store.Usage(r.Context(), usageDays)
	if err != nil {
		writeTicketError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, usage)
}

// maxStatsDays is the longest window the dashboard can ask for.
const maxStatsDays = 90

func (s *Server) stats(w http.ResponseWriter, r *http.Request, _ string) {
	days := usageDays
	if value := r.URL.Query().Get("days"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > maxStatsDays {
			writeError(w, http.StatusBadRequest, errors.New("days must be a whole number from 1 to 90"))
			return
		}
		days = parsed
	}
	repo := strings.TrimSpace(r.URL.Query().Get("repo"))
	stats, err := s.store.Stats(r.Context(), days, repo)
	if err != nil {
		writeTicketError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) listRepositories(w http.ResponseWriter, r *http.Request, tokenName string) {
	repositories, err := s.intake.Connected(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if repositories == nil {
		repositories = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"repositories": repositories, "name": tokenName})
}

func (s *Server) listAutomations(w http.ResponseWriter, r *http.Request, _ string) {
	automations, err := s.schedule.Status(r.Context())
	if err != nil {
		writeTicketError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"automations": automations})
}

type automationRequest struct {
	Name       string            `json:"name"`
	Repo       string            `json:"repo"`
	BaseBranch string            `json:"base_branch,omitempty"`
	Pipeline   string            `json:"pipeline"`
	Preset     string            `json:"preset"`
	Prompt     string            `json:"prompt"`
	Schedule   string            `json:"schedule"`
	Timezone   string            `json:"timezone"`
	Harness    string            `json:"harness"`
	Model      string            `json:"model"`
	RunsOn     []string          `json:"runs_on,omitempty"`
	Vars       map[string]string `json:"vars,omitempty"`
}

func (s *Server) resolveConnectedRepo(r *http.Request, repo string) (string, error) {
	connected, err := s.intake.Connected(r.Context())
	if err != nil {
		return "", err
	}
	for _, candidate := range connected {
		if strings.EqualFold(candidate, repo) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("repository %q is not connected", repo)
}

func (s *Server) validateAutomationInput(r *http.Request, name string, req automationRequest) (tickets.Automation, int, error) {
	name = strings.TrimSpace(name)
	if !factory.ValidName(name) {
		return tickets.Automation{}, http.StatusBadRequest, fmt.Errorf("name must start with a letter or digit and contain only letters, digits, hyphens and underscores")
	}
	repo := strings.TrimSpace(req.Repo)
	if repo == "" {
		return tickets.Automation{}, http.StatusBadRequest, errors.New("repo is required")
	}
	canonicalRepo, err := s.resolveConnectedRepo(r, repo)
	if err != nil {
		return tickets.Automation{}, http.StatusBadRequest, err
	}
	if err := runnerv1.ValidateBaseBranch(req.BaseBranch); err != nil {
		return tickets.Automation{}, http.StatusBadRequest, err
	}
	preset, err := sources.ResolvePipelineAlias(req.Pipeline, req.Preset)
	if err != nil {
		return tickets.Automation{}, http.StatusBadRequest, err
	}
	if preset == "" {
		return tickets.Automation{}, http.StatusBadRequest, errors.New("pipeline is required")
	}
	loaded := s.state().factory
	if loaded == nil {
		return tickets.Automation{}, http.StatusBadRequest, fmt.Errorf("pipeline %q does not exist", preset)
	}
	loadedPreset, ok := loaded.Preset(preset)
	if !ok {
		return tickets.Automation{}, http.StatusBadRequest, fmt.Errorf("pipeline %q does not exist", preset)
	}
	if _, err := loadedPreset.ResolveVars(req.Vars); err != nil {
		return tickets.Automation{}, http.StatusBadRequest, err
	}
	var vars map[string]string
	if len(req.Vars) > 0 {
		vars = maps.Clone(req.Vars)
	}
	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		return tickets.Automation{}, http.StatusBadRequest, errors.New("prompt is required")
	}
	harnessName := strings.TrimSpace(req.Harness)
	if err := factory.ValidateHarnessOverride(harnessName); err != nil {
		return tickets.Automation{}, http.StatusBadRequest, err
	}
	model := strings.TrimSpace(req.Model)
	runsOn, err := config.NormalizeLabels(req.RunsOn)
	if err != nil {
		return tickets.Automation{}, http.StatusBadRequest, fmt.Errorf("runs_on: %w", err)
	}
	schedule := strings.TrimSpace(req.Schedule)
	timezone := strings.TrimSpace(req.Timezone)
	if schedule != "" {
		if timezone == "" {
			timezone = "UTC"
		}
		if _, err := triggers.ParseCron(schedule, timezone); err != nil {
			return tickets.Automation{}, http.StatusBadRequest, err
		}
	} else if timezone != "" {
		return tickets.Automation{}, http.StatusBadRequest, errors.New("timezone requires schedule")
	}
	return tickets.Automation{
		Name:       name,
		Repo:       canonicalRepo,
		BaseBranch: req.BaseBranch,
		Pipeline:   preset,
		Preset:     preset,
		Prompt:     prompt,
		Schedule:   schedule,
		Timezone:   timezone,
		Harness:    harnessName,
		Model:      model,
		RunsOn:     runsOn,
		Vars:       vars,
	}, http.StatusOK, nil
}

func (s *Server) createAutomation(w http.ResponseWriter, r *http.Request, tokenName string) {
	var req automationRequest
	if !decodeJSON(w, r, maxRequestBytes, &req) {
		return
	}
	automation, status, err := s.validateAutomationInput(r, req.Name, req)
	if err != nil {
		writeError(w, status, err)
		return
	}
	if s.schedule.HasFileAutomation(automation.Name) {
		writeError(w, http.StatusConflict, fmt.Errorf("an automation named %q already exists in factory/automations/", automation.Name))
		return
	}
	automation.CreatedBy = tokenName
	created, err := s.store.CreateAutomation(r.Context(), automation)
	if err != nil {
		if errors.Is(err, tickets.ErrAutomationExists) {
			writeError(w, http.StatusConflict, err)
			return
		}
		writeTicketError(w, err)
		return
	}
	actorID, actorName := s.actorInfo(r, tokenName)
	s.audit(r, "automation.created", actorID, actorName, created.Name, "succeeded")
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) updateAutomation(w http.ResponseWriter, r *http.Request, tokenName string) {
	name := r.PathValue("name")
	if s.schedule.HasFileAutomation(name) {
		writeError(w, http.StatusConflict, errors.New("automations defined in factory/automations/ cannot be edited here"))
		return
	}
	var req automationRequest
	if !decodeJSON(w, r, maxRequestBytes, &req) {
		return
	}
	automation, status, err := s.validateAutomationInput(r, name, req)
	if err != nil {
		writeError(w, status, err)
		return
	}
	updated, err := s.store.UpdateAutomation(r.Context(), automation)
	if err != nil {
		writeTicketError(w, err)
		return
	}
	actorID, actorName := s.actorInfo(r, tokenName)
	s.audit(r, "automation.updated", actorID, actorName, updated.Name, "succeeded")
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) deleteAutomation(w http.ResponseWriter, r *http.Request, tokenName string) {
	name := r.PathValue("name")
	if s.schedule.HasFileAutomation(name) {
		writeError(w, http.StatusConflict, errors.New("automations defined in factory/automations/ cannot be deleted here"))
		return
	}
	removed, err := s.store.DeleteAutomation(r.Context(), name)
	if err != nil {
		writeTicketError(w, err)
		return
	}
	if !removed {
		writeError(w, http.StatusNotFound, tickets.ErrNotFound)
		return
	}
	actorID, actorName := s.actorInfo(r, tokenName)
	s.audit(r, "automation.deleted", actorID, actorName, name, "succeeded")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) runAutomation(w http.ResponseWriter, r *http.Request, tokenName string) {
	var request struct {
		Prompt     *string            `json:"prompt"`
		Repo       *string            `json:"repo"`
		BaseBranch *string            `json:"base_branch"`
		Pipeline   *string            `json:"pipeline"`
		Preset     *string            `json:"preset"`
		Harness    *string            `json:"harness"`
		Model      *string            `json:"model"`
		RunsOn     *[]string          `json:"runs_on"`
		Vars       *map[string]string `json:"vars"`
	}
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
		err := json.NewDecoder(r.Body).Decode(&request)
		if err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
			return
		}
	}
	var overrides sources.RunOverrides
	if request.Prompt != nil {
		overrides.Prompt = strings.TrimSpace(*request.Prompt)
		if overrides.Prompt == "" {
			writeError(w, http.StatusBadRequest, errors.New("prompt cannot be empty"))
			return
		}
	}
	if request.Repo != nil {
		repo := strings.TrimSpace(*request.Repo)
		if repo == "" {
			writeError(w, http.StatusBadRequest, errors.New("repo cannot be empty"))
			return
		}
		canonicalRepo, err := s.resolveConnectedRepo(r, repo)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		overrides.Repo = canonicalRepo
	}
	if request.BaseBranch != nil {
		if err := runnerv1.ValidateBaseBranch(*request.BaseBranch); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		overrides.BaseBranch = *request.BaseBranch
		overrides.OverrideBaseBranch = true
	}
	if request.Pipeline != nil || request.Preset != nil {
		var p, leg string
		if request.Pipeline != nil {
			p = strings.TrimSpace(*request.Pipeline)
		}
		if request.Preset != nil {
			leg = strings.TrimSpace(*request.Preset)
		}
		if request.Pipeline != nil && request.Preset != nil && p != leg {
			writeError(w, http.StatusBadRequest, fmt.Errorf("conflicting pipeline %q and preset %q; specify only pipeline", p, leg))
			return
		}
		preset := p
		if preset == "" {
			preset = leg
		}
		if preset == "" {
			writeError(w, http.StatusBadRequest, errors.New("pipeline cannot be empty"))
			return
		}
		loaded := s.state().factory
		if loaded == nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("pipeline %q does not exist", preset))
			return
		}
		if _, ok := loaded.Preset(preset); !ok {
			writeError(w, http.StatusBadRequest, fmt.Errorf("pipeline %q does not exist", preset))
			return
		}
		overrides.Preset = preset
	}
	if request.Harness != nil {
		harnessName := strings.TrimSpace(*request.Harness)
		if err := factory.ValidateHarnessOverride(harnessName); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		overrides.Harness = harnessName
		overrides.OverrideHarness = true
	}
	if request.Model != nil {
		overrides.Model = strings.TrimSpace(*request.Model)
		overrides.OverrideModel = true
	}
	if request.RunsOn != nil {
		runsOn, err := config.NormalizeLabels(*request.RunsOn)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("runs_on: %w", err))
			return
		}
		overrides.RunsOn = runsOn
		overrides.OverrideRunsOn = true
	}
	if request.Vars != nil {
		overrides.Vars = maps.Clone(*request.Vars)
		overrides.OverrideVars = true
	}
	ticket, created, err := s.schedule.RunNow(r.Context(), r.PathValue("name"), tokenName, overrides)
	if err != nil {
		writeTicketError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
		actorID, actorName := s.actorInfo(r, tokenName)
		s.audit(r, "job.started", actorID, actorName, ticket.ID, "succeeded")
	}
	s.writeTicket(w, r, status, ticket)
}

// triggerView describes a downstream pipeline trigger on /api/v1/pipelines and /api/v1/presets.
type triggerView struct {
	Pipeline string            `json:"pipeline"`
	Preset   string            `json:"preset"`
	Vars     map[string]string `json:"vars,omitempty"`
}

// presetView is what the New job form and Settings show of a pipeline: its name,
// what it does, any inheritance or model overrides, and its steps in order.
type presetView struct {
	Name          string                   `json:"name"`
	Description   string                   `json:"description"`
	Extends       string                   `json:"extends,omitempty"`
	Harness       string                   `json:"harness,omitempty"`
	Model         string                   `json:"model,omitempty"`
	RunsOn        []string                 `json:"runs_on,omitempty"`
	TimeoutMillis int64                    `json:"timeout_millis,omitempty"`
	Inputs        map[string]factory.Input `json:"inputs,omitempty"`
	OnMerge       []triggerView            `json:"on_merge,omitempty"`
	Steps         []presetStepView         `json:"steps"`
}

// presetStepView is one step on /api/v1/pipelines and /api/v1/presets: its command, any referenced
// factory scripts, timeouts, and the resolved agents it runs.
type presetStepView struct {
	Name              string               `json:"name"`
	Run               string               `json:"run,omitempty"`
	Gate              *runnerv1.Gate       `json:"gate,omitempty"`
	Trigger           *triggerView         `json:"trigger,omitempty"`
	Scripts           []factory.StepScript `json:"scripts,omitempty"`
	TimeoutMillis     int64                `json:"timeout_millis,omitempty"`
	IdleTimeoutMillis int64                `json:"idle_timeout_millis,omitempty"`
	Agents            []runnerv1.Agent     `json:"agents"`
}

// stepView is one step and the agents it runs, with their harness and model.
type stepView struct {
	Name   string           `json:"name"`
	Agents []runnerv1.Agent `json:"agents"`
}

func stepViews(loaded *factory.Factory, preset factory.Preset) []stepView {
	steps := make([]stepView, 0, len(preset.Steps))
	for _, step := range preset.Steps {
		steps = append(steps, stepView{Name: step.Name, Agents: loaded.StepAgents(preset.EffectiveStep(step))})
	}
	return steps
}

func presetStepViews(loaded *factory.Factory, preset factory.Preset) []presetStepView {
	steps := make([]presetStepView, 0, len(preset.Steps))
	for _, step := range preset.Steps {
		effective := preset.EffectiveStep(step)
		var trigger *triggerView
		if effective.Trigger != nil {
			trigger = &triggerView{
				Pipeline: effective.Trigger.Preset,
				Preset:   effective.Trigger.Preset,
				Vars:     maps.Clone(effective.Trigger.Vars),
			}
		}
		steps = append(steps, presetStepView{
			Name:              step.Name,
			Run:               strings.TrimRight(step.Run, "\n"),
			Gate:              effective.Gate,
			Trigger:           trigger,
			Scripts:           loaded.StepScripts(effective),
			TimeoutMillis:     step.TimeoutMillis,
			IdleTimeoutMillis: step.IdleTimeoutMillis,
			Agents:            loaded.StepAgents(effective),
		})
	}
	return steps
}

func presetViews(loaded *factory.Factory) []presetView {
	views := make([]presetView, 0, len(loaded.Presets))
	for name, preset := range loaded.Presets {
		var inputs map[string]factory.Input
		if len(preset.Inputs) > 0 {
			inputs = make(map[string]factory.Input, len(preset.Inputs))
			for inputName, spec := range preset.Inputs {
				copied := factory.Input{Description: spec.Description}
				if spec.Default != nil {
					val := *spec.Default
					copied.Default = &val
				}
				inputs[inputName] = copied
			}
		}
		var onMerge []triggerView
		if len(preset.OnMerge) > 0 {
			onMerge = make([]triggerView, len(preset.OnMerge))
			for i, spec := range preset.OnMerge {
				copied := triggerView{Pipeline: spec.Preset, Preset: spec.Preset}
				if len(spec.Vars) > 0 {
					copied.Vars = maps.Clone(spec.Vars)
				}
				onMerge[i] = copied
			}
		}
		views = append(views, presetView{
			Name:          name,
			Description:   preset.Description,
			Extends:       preset.Extends,
			Harness:       preset.Harness,
			Model:         preset.Model,
			RunsOn:        slices.Clone(preset.RunsOn),
			TimeoutMillis: preset.Timeout.Milliseconds(),
			Inputs:        inputs,
			OnMerge:       onMerge,
			Steps:         presetStepViews(loaded, preset),
		})
	}
	sort.Slice(views, func(a, b int) bool { return views[a].Name < views[b].Name })
	return views
}

func (s *Server) listPresets(w http.ResponseWriter, _ *http.Request, _ string) {
	st := s.state()
	body := map[string]any{
		"pipelines": st.presets,
		"presets":   st.presets,
		"default":   st.config.Server.EffectiveDefaultPipeline(),
	}
	if st.factory != nil && len(st.factory.Updates) > 0 {
		body["updates"] = st.factory.Updates
	}
	writeJSON(w, http.StatusOK, body)
}
