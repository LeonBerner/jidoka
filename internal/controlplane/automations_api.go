package controlplane

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/sources"
	"github.com/LeonBerner/jidoka/internal/triggers"
)

type automationAPI struct{ server *Server }

func (a automationAPI) ListAutomations(ctx context.Context, _ *connect.Request[jidokav1.ListAutomationsRequest]) (*connect.Response[jidokav1.ListAutomationsResponse], error) {
	automations, err := a.server.automationMessages(ctx)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.ListAutomationsResponse{Automations: automations}), nil
}

func (a automationAPI) CreateAutomation(ctx context.Context, request *connect.Request[jidokav1.CreateAutomationRequest]) (*connect.Response[jidokav1.CreateAutomationResponse], error) {
	s, msg := a.server, request.Msg
	automation, err := s.automationFromSpec(ctx, msg.Name, msg.Spec)
	if err != nil {
		return nil, err
	}
	if s.schedule.HasFileAutomation(automation.Name) {
		return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("an automation named %q already exists in factory/automations/", automation.Name))
	}
	if err := s.maySaveAutomation(ctx, &automation); err != nil {
		return nil, apiError(err)
	}
	created, err := s.factoryStore.CreateAutomation(ctx, automation)
	switch {
	case errors.Is(err, factory.ErrAutomationExists):
		return nil, connect.NewError(connect.CodeAlreadyExists, err)
	case err != nil:
		return nil, apiError(err)
	}
	s.auditAPI(ctx, request, "automation.created", created.Name)
	saved, err := s.automationMessage(ctx, created.Name)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.CreateAutomationResponse{Automation: saved}), nil
}

// maySaveAutomation checks that the caller may have the automation write to its
// repository, and makes it act for them from now on. Each scheduled start checks
// them again.
func (s *Server) maySaveAutomation(ctx context.Context, automation *factory.SavedAutomation) error {
	actsFor, err := s.actsFor(ctx)
	if err != nil {
		return err
	}
	automation.CreatedBy, _ = actsFor.User()
	return s.access.Check(ctx, access.Request{ActsFor: actsFor, Repo: automation.Repo, Action: "save an automation that works", Target: automation.Name})
}

// checkAutomation checks that the caller may read the repository the automation
// works in now. Whoever may not is told that there is no such automation. That is
// enough to move it to another repository, as it is to delete it: Jidoka then does
// less in the one it leaves.
func (s *Server) checkAutomation(ctx context.Context, name, action string) error {
	automation, err := s.schedule.Automation(ctx, name)
	if err != nil {
		return err
	}
	actsFor, err := s.actsFor(ctx)
	if err != nil {
		return err
	}
	return s.checkExisting(ctx, access.Request{ActsFor: actsFor, Repo: automation.Repo, Reads: true, Action: action, Target: name})
}

func (a automationAPI) UpdateAutomation(ctx context.Context, request *connect.Request[jidokav1.UpdateAutomationRequest]) (*connect.Response[jidokav1.UpdateAutomationResponse], error) {
	s, msg := a.server, request.Msg
	if err := s.checkAutomation(ctx, msg.Name, "change an automation"); err != nil {
		return nil, automationError(err, msg.Name)
	}
	if s.schedule.HasFileAutomation(msg.Name) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("automations defined in factory/automations/ cannot be edited here"))
	}
	automation, err := s.automationFromSpec(ctx, msg.Name, msg.Spec)
	if err != nil {
		return nil, err
	}
	if err := s.maySaveAutomation(ctx, &automation); err != nil {
		return nil, apiError(err)
	}
	updated, err := s.factoryStore.UpdateAutomation(ctx, automation)
	if err != nil {
		return nil, automationError(err, msg.Name)
	}
	s.auditAPI(ctx, request, "automation.updated", updated.Name)
	saved, err := s.automationMessage(ctx, updated.Name)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.UpdateAutomationResponse{Automation: saved}), nil
}

func (a automationAPI) DeleteAutomation(ctx context.Context, request *connect.Request[jidokav1.DeleteAutomationRequest]) (*connect.Response[jidokav1.DeleteAutomationResponse], error) {
	s, name := a.server, request.Msg.GetName()
	if _, err := s.automationMessage(ctx, name); err != nil {
		return nil, automationError(err, name)
	}
	if s.schedule.HasFileAutomation(name) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("automations defined in factory/automations/ cannot be deleted here"))
	}
	removed, err := s.factoryStore.DeleteAutomation(ctx, name)
	if err != nil {
		return nil, apiError(err)
	}
	if !removed {
		return nil, automationError(factory.ErrNotFound, name)
	}
	s.auditAPI(ctx, request, "automation.deleted", name)
	return connect.NewResponse(&jidokav1.DeleteAutomationResponse{}), nil
}

func (a automationAPI) RunAutomation(ctx context.Context, request *connect.Request[jidokav1.RunAutomationRequest]) (*connect.Response[jidokav1.RunAutomationResponse], error) {
	s, msg := a.server, request.Msg
	if err := s.checkAutomation(ctx, msg.Name, "run an automation"); err != nil {
		return nil, automationError(err, msg.Name)
	}
	overrides, err := s.runOverrides(ctx, msg)
	if err != nil {
		return nil, err
	}
	caller, _ := principalFromContext(ctx)
	actsFor, err := s.actsFor(ctx)
	if err != nil {
		return nil, apiError(err)
	}
	record, created, err := s.schedule.RunNow(ctx, msg.Name, caller.Name, actsFor, overrides)
	if err != nil {
		return nil, automationError(err, msg.Name)
	}
	if created {
		s.auditAPI(ctx, request, "job.started", record.ID)
	} else if _, err := s.readableJob(ctx, record.ID); err != nil {
		// The job it still has may be in another repository.
		return nil, err
	}
	job, err := s.jobFor(ctx, record)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.RunAutomationResponse{Job: job, Created: created}), nil
}

func automationError(err error, name string) error {
	if errors.Is(err, factory.ErrNotFound) || errors.Is(err, jobstore.ErrNotFound) {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("no automation is named %q", name))
	}
	return apiError(err)
}

func invalidArgument(format string, args ...any) error {
	return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(format, args...))
}

// connectedRepo is the spelling the connected repository has, which the
// request may have written in other letter case. It fails with
// INVALID_ARGUMENT for a repository that is not connected.
func (s *Server) connectedRepo(ctx context.Context, repo string) (string, error) {
	connected, err := s.intake.Connected(ctx)
	if err != nil {
		return "", apiError(err)
	}
	for _, candidate := range connected {
		if strings.EqualFold(candidate, repo) {
			return candidate, nil
		}
	}
	return "", invalidArgument("repository %q is not connected", repo)
}

func (s *Server) loadedPipeline(name string) (factory.Pipeline, error) {
	if loaded := s.state().factory; loaded != nil {
		if pipeline, ok := loaded.Pipeline(name); ok {
			return pipeline, nil
		}
	}
	return factory.Pipeline{}, invalidArgument("pipeline %q does not exist", name)
}

// Every fault is INVALID_ARGUMENT.
func (s *Server) automationFromSpec(ctx context.Context, name string, spec *jidokav1.AutomationSpec) (factory.SavedAutomation, error) {
	name = strings.TrimSpace(name)
	if !factory.ValidName(name) {
		return factory.SavedAutomation{}, invalidArgument("name must start with a letter or digit and contain only letters, digits, hyphens and underscores")
	}
	repo := strings.TrimSpace(spec.GetRepository())
	if repo == "" {
		return factory.SavedAutomation{}, invalidArgument("repository is required")
	}
	canonicalRepo, err := s.connectedRepo(ctx, repo)
	if err != nil {
		return factory.SavedAutomation{}, err
	}
	if err := runnerv1.ValidateBaseBranch(spec.GetBaseBranch()); err != nil {
		return factory.SavedAutomation{}, invalidArgument("%w", err)
	}
	pipeline := strings.TrimSpace(spec.GetPipeline())
	if pipeline == "" {
		return factory.SavedAutomation{}, invalidArgument("pipeline is required")
	}
	definition, err := s.loadedPipeline(pipeline)
	if err != nil {
		return factory.SavedAutomation{}, err
	}
	if _, err := definition.ResolveVars(spec.GetInputs()); err != nil {
		return factory.SavedAutomation{}, invalidArgument("%w", err)
	}
	var inputs map[string]string
	if len(spec.GetInputs()) > 0 {
		inputs = maps.Clone(spec.GetInputs())
	}
	prompt := strings.TrimSpace(spec.GetPrompt())
	if prompt == "" {
		return factory.SavedAutomation{}, invalidArgument("prompt is required")
	}
	override := overrideOf(spec)
	if err := harness.ValidateOverride(override); err != nil {
		return factory.SavedAutomation{}, invalidArgument("%w", err)
	}
	if err := definition.CheckOverride(override); err != nil {
		return factory.SavedAutomation{}, invalidArgument("%w", err)
	}
	runsOn, err := config.NormalizeLabels(spec.GetRunsOn())
	if err != nil {
		return factory.SavedAutomation{}, invalidArgument("runs_on: %w", err)
	}
	schedule := strings.TrimSpace(spec.GetSchedule())
	timezone := strings.TrimSpace(spec.GetTimezone())
	if schedule != "" {
		if timezone == "" {
			timezone = "UTC"
		}
		if _, err := triggers.ParseCron(schedule, timezone); err != nil {
			return factory.SavedAutomation{}, invalidArgument("%w", err)
		}
	} else if timezone != "" {
		return factory.SavedAutomation{}, invalidArgument("timezone requires schedule")
	}
	budget, err := budgetFromAPI("budget", spec.GetBudget())
	if err != nil {
		return factory.SavedAutomation{}, err
	}
	daily, err := budgetFromAPI("daily_budget", spec.GetDailyBudget())
	if err != nil {
		return factory.SavedAutomation{}, err
	}
	return factory.SavedAutomation{
		Name:        name,
		Repo:        canonicalRepo,
		BaseBranch:  spec.GetBaseBranch(),
		Pipeline:    pipeline,
		Prompt:      prompt,
		Schedule:    schedule,
		Timezone:    timezone,
		Override:    override,
		RunsOn:      runsOn,
		Vars:        inputs,
		Budget:      budget,
		DailyBudget: daily,
	}, nil
}

// overrideOf reads the override a request or an automation sets.
func overrideOf(message interface {
	GetHarness() string
	GetModel() string
	GetEffort() string
	GetAdvisor() string
}) harness.Override {
	return harness.TrimOverride(harness.Override{Harness: message.GetHarness(), Model: message.GetModel(), Effort: message.GetEffort(), Advisor: message.GetAdvisor()})
}

// A field the request leaves unset is not an override.
func (s *Server) runOverrides(ctx context.Context, msg *jidokav1.RunAutomationRequest) (sources.RunOverrides, error) {
	var overrides sources.RunOverrides
	if msg.Prompt != nil {
		overrides.Prompt = strings.TrimSpace(msg.GetPrompt())
		if overrides.Prompt == "" {
			return overrides, invalidArgument("prompt cannot be empty")
		}
	}
	if msg.Repository != nil {
		repo := strings.TrimSpace(msg.GetRepository())
		if repo == "" {
			return overrides, invalidArgument("repository cannot be empty")
		}
		canonicalRepo, err := s.connectedRepo(ctx, repo)
		if err != nil {
			return overrides, err
		}
		overrides.Repo = canonicalRepo
	}
	if msg.BaseBranch != nil {
		if err := runnerv1.ValidateBaseBranch(msg.GetBaseBranch()); err != nil {
			return overrides, invalidArgument("%w", err)
		}
		overrides.BaseBranch = msg.GetBaseBranch()
		overrides.OverrideBaseBranch = true
	}
	if msg.Pipeline != nil {
		pipeline := strings.TrimSpace(msg.GetPipeline())
		if pipeline == "" {
			return overrides, invalidArgument("pipeline cannot be empty")
		}
		if _, err := s.loadedPipeline(pipeline); err != nil {
			return overrides, err
		}
		overrides.Pipeline = pipeline
	}
	overrides.Override = overrideOf(msg)
	if err := harness.ValidateOverride(overrides.Override); err != nil {
		return overrides, invalidArgument("%w", err)
	}
	overrides.OverrideHarness = msg.Harness != nil
	overrides.OverrideModel = msg.Model != nil
	overrides.OverrideEffort = msg.Effort != nil
	overrides.OverrideAdvisor = msg.Advisor != nil
	if msg.RunsOn != nil {
		runsOn, err := config.NormalizeLabels(msg.RunsOn.Labels)
		if err != nil {
			return overrides, invalidArgument("runs_on: %w", err)
		}
		overrides.RunsOn = runsOn
		overrides.OverrideRunsOn = true
	}
	if msg.Inputs != nil {
		overrides.Vars = maps.Clone(msg.Inputs.Values)
		overrides.OverrideVars = true
	}
	return overrides, nil
}

// automationMessages leaves out the automations of repositories the caller may not
// read.
func (s *Server) automationMessages(ctx context.Context) ([]*jidokav1.Automation, error) {
	statuses, err := s.schedule.Status(ctx)
	if err != nil {
		return nil, err
	}
	var repos []string
	for _, status := range statuses {
		repos = append(repos, status.Repo)
		if status.LastJob != nil {
			repos = append(repos, status.LastJob.Job.Repo)
		}
	}
	slices.Sort(repos)
	readable, err := s.readable(ctx, slices.Compact(repos))
	if err != nil {
		return nil, err
	}
	running, err := s.runs.RunningJobIDs(ctx)
	if err != nil {
		return nil, err
	}
	users, err := s.identity.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	logins := make(map[string]string, len(users))
	for _, user := range users {
		logins[user.ID] = user.GitHubLogin()
	}
	members := memberNames(users)
	loaded := s.state().factory
	automations := make([]*jidokav1.Automation, 0, len(statuses))
	for _, status := range statuses {
		if !readable.Has(status.Repo) {
			continue
		}
		automation := &jidokav1.Automation{
			Name: status.Name,
			Spec: &jidokav1.AutomationSpec{
				Repository:  status.Repo,
				BaseBranch:  status.BaseBranch,
				Pipeline:    status.Pipeline,
				Prompt:      status.Prompt,
				Schedule:    status.Schedule,
				Timezone:    status.Timezone,
				Harness:     status.Harness,
				Model:       status.Model,
				Effort:      status.Effort,
				Advisor:     status.Advisor,
				RunsOn:      status.RunsOn,
				Inputs:      status.Vars,
				Budget:      budgetToAPI(status.Budget),
				DailyBudget: budgetToAPI(status.DailyBudget),
			},
			NextDue:   timestampPointer(status.NextDue),
			Editable:  status.Editable,
			CreatedBy: logins[status.CreatedBy],
			Paused:    status.Paused,
		}
		// The automation may have moved here from a repository they may not read.
		if last := status.LastJob; last != nil && readable.Has(last.Job.Repo) {
			job := s.jobMessage(last.Job, jobStateOf(last.Job.State, running[last.ID]), effectiveRunsOnFrom(loaded, last.Job), members)
			automation.LastJob = &jidokav1.LastJob{Job: job, Outcome: last.Outcome}
		}
		automations = append(automations, automation)
	}
	return automations, nil
}

func (s *Server) automationMessage(ctx context.Context, name string) (*jidokav1.Automation, error) {
	automations, err := s.automationMessages(ctx)
	if err != nil {
		return nil, err
	}
	for _, automation := range automations {
		if automation.Name == name {
			return automation, nil
		}
	}
	return nil, factory.ErrNotFound
}
