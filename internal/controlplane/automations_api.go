package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/sources"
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
	automation, err := s.checkedAutomation(ctx, msg.Name, msg.Spec)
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

func (s *Server) maySaveAutomation(ctx context.Context, automation *factory.Automation) error {
	actsFor, err := s.actsFor(ctx)
	if err != nil {
		return err
	}
	automation.CreatedBy, _ = actsFor.User()
	return s.access.Check(ctx, access.Request{ActsFor: actsFor, Repo: automation.Repo, Action: "save an automation that works", Target: automation.Name})
}

// A caller who may not read the repository is told that there is no such
// automation.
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
	automation, err := s.checkedAutomation(ctx, msg.Name, msg.Spec)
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
	caller, _ := principalFromContext(ctx)
	actsFor, err := s.actsFor(ctx)
	if err != nil {
		return nil, apiError(err)
	}
	record, created, err := s.schedule.RunNow(ctx, msg.Name, caller.Name, actsFor, runOverrides(msg))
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

func (s *Server) checkedAutomation(ctx context.Context, name string, spec *jidokav1.AutomationSpec) (factory.Automation, error) {
	automation, err := automationFromAPI(name, spec).Check()
	if err != nil {
		return factory.Automation{}, invalidArgument("%w", err)
	}
	connected, err := s.intake.Connected(ctx)
	if err != nil {
		return factory.Automation{}, apiError(err)
	}
	if err := s.state().live.Factory.CheckAutomation(automation, connected); err != nil {
		return factory.Automation{}, invalidArgument("%w", err)
	}
	for _, listed := range connected {
		if strings.EqualFold(listed, automation.Repo) {
			automation.Repo = listed
		}
	}
	return automation, nil
}

func automationFromAPI(name string, spec *jidokav1.AutomationSpec) factory.Automation {
	return factory.Automation{
		Name:        name,
		Repo:        spec.GetRepository(),
		BaseBranch:  spec.GetBaseBranch(),
		Pipeline:    spec.GetPipeline(),
		Prompt:      spec.GetPrompt(),
		Schedule:    spec.GetSchedule(),
		Timezone:    spec.GetTimezone(),
		Override:    overrideOf(spec),
		RunsOn:      spec.GetRunsOn(),
		Vars:        spec.GetInputs(),
		Budget:      budgetOf(spec.GetBudget()),
		DailyBudget: budgetOf(spec.GetDailyBudget()),
	}
}

func automationToAPI(automation factory.Automation) *jidokav1.AutomationSpec {
	return &jidokav1.AutomationSpec{
		Repository:  automation.Repo,
		BaseBranch:  automation.BaseBranch,
		Pipeline:    automation.Pipeline,
		Prompt:      automation.Prompt,
		Schedule:    automation.Schedule,
		Timezone:    automation.Timezone,
		Harness:     automation.Harness,
		Model:       automation.Model,
		Effort:      automation.Effort,
		Advisor:     automation.Advisor,
		RunsOn:      automation.RunsOn,
		Inputs:      automation.Vars,
		Budget:      budgetToAPI(automation.Budget),
		DailyBudget: budgetToAPI(automation.DailyBudget),
	}
}

func overrideOf(message interface {
	GetHarness() string
	GetModel() string
	GetEffort() string
	GetAdvisor() string
}) harness.Override {
	return harness.TrimOverride(harness.Override{Harness: message.GetHarness(), Model: message.GetModel(), Effort: message.GetEffort(), Advisor: message.GetAdvisor()})
}

func runOverrides(msg *jidokav1.RunAutomationRequest) sources.RunOverrides {
	overrides := sources.RunOverrides{
		Prompt:     msg.Prompt,
		Repo:       msg.Repository,
		BaseBranch: msg.BaseBranch,
		Pipeline:   msg.Pipeline,
		Harness:    msg.Harness,
		Model:      msg.Model,
		Effort:     msg.Effort,
		Advisor:    msg.Advisor,
	}
	if msg.RunsOn != nil {
		overrides.RunsOn = &msg.RunsOn.Labels
	}
	if msg.Inputs != nil {
		overrides.Vars = &msg.Inputs.Values
	}
	return overrides
}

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
	loaded := s.state().live.Factory
	automations := make([]*jidokav1.Automation, 0, len(statuses))
	for _, status := range statuses {
		if !readable.Has(status.Repo) {
			continue
		}
		automation := &jidokav1.Automation{
			Name:      status.Name,
			Spec:      automationToAPI(status.Automation),
			NextDue:   timestampPointer(status.NextDue),
			Editable:  status.Saved,
			CreatedBy: logins[status.CreatedBy],
			Paused:    status.Paused,
		}
		// The automation may be one that moved here from a repository they may not read.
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
