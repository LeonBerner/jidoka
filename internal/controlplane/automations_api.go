package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/jobs/access"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/sources"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

type automationAPI struct {
	current      *current
	callers      apicall.Callers
	views        jobViews
	store        *jobstore.Store
	identity     *identity.Store
	access       *access.Checker
	factoryStore *factory.Store
	schedule     *sources.Schedule
	intake       *sources.Intake
	auditLog     *apicall.AuditLog
}

func (a automationAPI) ListAutomations(ctx context.Context, _ *connect.Request[jidokav1.ListAutomationsRequest]) (*connect.Response[jidokav1.ListAutomationsResponse], error) {
	automations, err := a.automationMessages(ctx)
	if err != nil {
		return nil, apicall.Error(err)
	}
	return connect.NewResponse(&jidokav1.ListAutomationsResponse{Automations: automations}), nil
}

func (a automationAPI) CreateAutomation(ctx context.Context, request *connect.Request[jidokav1.CreateAutomationRequest]) (*connect.Response[jidokav1.CreateAutomationResponse], error) {
	msg := request.Msg
	automation, err := a.checkedAutomation(ctx, msg.Name, msg.Spec)
	if err != nil {
		return nil, err
	}
	if a.schedule.HasFileAutomation(automation.Name) {
		return nil, connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("an automation named %q already exists in factory/automations/", automation.Name))
	}
	if err := a.maySaveAutomation(ctx, &automation); err != nil {
		return nil, apicall.Error(err)
	}
	created, err := a.factoryStore.CreateAutomation(ctx, automation)
	switch {
	case errors.Is(err, factory.ErrAutomationExists):
		return nil, connect.NewError(connect.CodeAlreadyExists, err)
	case err != nil:
		return nil, apicall.Error(err)
	}
	a.auditLog.Succeeded(ctx, request, "automation.created", created.Name)
	saved, err := a.automationMessage(ctx, created.Name)
	if err != nil {
		return nil, apicall.Error(err)
	}
	return connect.NewResponse(&jidokav1.CreateAutomationResponse{Automation: saved}), nil
}

func (a automationAPI) maySaveAutomation(ctx context.Context, automation *factory.Automation) error {
	actsFor, err := a.callers.ActsFor(ctx)
	if err != nil {
		return err
	}
	automation.CreatedBy, _ = actsFor.User()
	return a.access.Check(ctx, access.Request{ActsFor: actsFor, Repo: automation.Repo, Action: "save an automation that works", Target: automation.Name})
}

// A caller who may not read the repository is told that there is no such
// automation.
func (a automationAPI) checkAutomation(ctx context.Context, name, action string) error {
	automation, err := a.schedule.Automation(ctx, name)
	if err != nil {
		return err
	}
	actsFor, err := a.callers.ActsFor(ctx)
	if err != nil {
		return err
	}
	return a.callers.CheckExisting(ctx, access.Request{ActsFor: actsFor, Repo: automation.Repo, Reads: true, Action: action, Target: name})
}

func (a automationAPI) UpdateAutomation(ctx context.Context, request *connect.Request[jidokav1.UpdateAutomationRequest]) (*connect.Response[jidokav1.UpdateAutomationResponse], error) {
	msg := request.Msg
	if err := a.checkAutomation(ctx, msg.Name, "change an automation"); err != nil {
		return nil, automationError(err, msg.Name)
	}
	if a.schedule.HasFileAutomation(msg.Name) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("automations defined in factory/automations/ cannot be edited here"))
	}
	automation, err := a.checkedAutomation(ctx, msg.Name, msg.Spec)
	if err != nil {
		return nil, err
	}
	if err := a.maySaveAutomation(ctx, &automation); err != nil {
		return nil, apicall.Error(err)
	}
	updated, err := a.factoryStore.UpdateAutomation(ctx, automation)
	if err != nil {
		return nil, automationError(err, msg.Name)
	}
	a.auditLog.Succeeded(ctx, request, "automation.updated", updated.Name)
	saved, err := a.automationMessage(ctx, updated.Name)
	if err != nil {
		return nil, apicall.Error(err)
	}
	return connect.NewResponse(&jidokav1.UpdateAutomationResponse{Automation: saved}), nil
}

func (a automationAPI) DeleteAutomation(ctx context.Context, request *connect.Request[jidokav1.DeleteAutomationRequest]) (*connect.Response[jidokav1.DeleteAutomationResponse], error) {
	name := request.Msg.GetName()
	if _, err := a.automationMessage(ctx, name); err != nil {
		return nil, automationError(err, name)
	}
	if a.schedule.HasFileAutomation(name) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("automations defined in factory/automations/ cannot be deleted here"))
	}
	removed, err := a.factoryStore.DeleteAutomation(ctx, name)
	if err != nil {
		return nil, apicall.Error(err)
	}
	if !removed {
		return nil, automationError(factory.ErrNotFound, name)
	}
	a.auditLog.Succeeded(ctx, request, "automation.deleted", name)
	return connect.NewResponse(&jidokav1.DeleteAutomationResponse{}), nil
}

func (a automationAPI) RunAutomation(ctx context.Context, request *connect.Request[jidokav1.RunAutomationRequest]) (*connect.Response[jidokav1.RunAutomationResponse], error) {
	msg := request.Msg
	if err := a.checkAutomation(ctx, msg.Name, "run an automation"); err != nil {
		return nil, automationError(err, msg.Name)
	}
	caller, _ := principalFromContext(ctx)
	actsFor, err := a.callers.ActsFor(ctx)
	if err != nil {
		return nil, apicall.Error(err)
	}
	record, created, err := a.schedule.RunNow(ctx, msg.Name, caller.Name, actsFor, runOverrides(msg))
	if err != nil {
		return nil, automationError(err, msg.Name)
	}
	if created {
		a.auditLog.Succeeded(ctx, request, "job.started", record.ID)
	} else if _, err := a.callers.ReadableJob(ctx, record.ID); err != nil {
		// The job it still has may be in another repository.
		return nil, err
	}
	job, err := a.views.jobFor(ctx, record)
	if err != nil {
		return nil, apicall.Error(err)
	}
	return connect.NewResponse(&jidokav1.RunAutomationResponse{Job: job, Created: created}), nil
}

func automationError(err error, name string) error {
	if errors.Is(err, factory.ErrNotFound) || errors.Is(err, jobstore.ErrNotFound) {
		return connect.NewError(connect.CodeNotFound, fmt.Errorf("no automation is named %q", name))
	}
	return apicall.Error(err)
}

func (a automationAPI) checkedAutomation(ctx context.Context, name string, spec *jidokav1.AutomationSpec) (factory.Automation, error) {
	automation, err := automationFromAPI(name, spec).Check()
	if err != nil {
		return factory.Automation{}, apicall.Invalid("%w", err)
	}
	connected, err := a.intake.Connected(ctx)
	if err != nil {
		return factory.Automation{}, apicall.Error(err)
	}
	if err := a.current.Settings().Factory.CheckAutomation(automation, connected); err != nil {
		return factory.Automation{}, apicall.Invalid("%w", err)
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
		Name:         name,
		Repo:         spec.GetRepository(),
		BaseBranch:   spec.GetBaseBranch(),
		Pipeline:     spec.GetPipeline(),
		Prompt:       spec.GetPrompt(),
		Schedule:     spec.GetSchedule(),
		Timezone:     spec.GetTimezone(),
		AgentOptions: overrideOf(spec),
		RunsOn:       spec.GetRunsOn(),
		Vars:         spec.GetInputs(),
		Budget:       budgetOf(spec.GetBudget()),
		DailyBudget:  budgetOf(spec.GetDailyBudget()),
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
}) contract.AgentOptions {
	return contract.TrimAgentOptions(contract.AgentOptions{Harness: message.GetHarness(), Model: message.GetModel(), Effort: message.GetEffort(), Advisor: message.GetAdvisor()})
}

func trimmed(value *string) *string {
	if value == nil {
		return nil
	}
	return new(strings.TrimSpace(*value))
}

func runOverrides(msg *jidokav1.RunAutomationRequest) sources.RunOverrides {
	overrides := sources.RunOverrides{
		Prompt:     msg.Prompt,
		Repo:       msg.Repository,
		BaseBranch: msg.BaseBranch,
		Pipeline:   msg.Pipeline,
		Options: contract.AgentOptionChanges{
			Harness: trimmed(msg.Harness), Model: trimmed(msg.Model), Effort: trimmed(msg.Effort), Advisor: trimmed(msg.Advisor),
		},
	}
	if msg.RunsOn != nil {
		overrides.RunsOn = &msg.RunsOn.Labels
	}
	if msg.Inputs != nil {
		overrides.Vars = &msg.Inputs.Values
	}
	return overrides
}

func (a automationAPI) automationMessages(ctx context.Context) ([]*jidokav1.Automation, error) {
	statuses, err := a.schedule.Status(ctx)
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
	readable, err := a.callers.Readable(ctx, slices.Compact(repos))
	if err != nil {
		return nil, err
	}
	running, err := a.store.RunningJobIDs(ctx)
	if err != nil {
		return nil, err
	}
	users, err := a.identity.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	logins := make(map[string]string, len(users))
	for _, user := range users {
		logins[user.ID] = user.GitHubLogin()
	}
	members := memberNames(users)
	loaded := a.current.Settings().Factory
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
			job := a.views.jobMessage(last.Job, jobStateOf(last.Job.State, running[last.ID]), effectiveRunsOnFrom(loaded, last.Job), members)
			automation.LastJob = &jidokav1.LastJob{Job: job, Outcome: last.Outcome}
		}
		automations = append(automations, automation)
	}
	return automations, nil
}

func (a automationAPI) automationMessage(ctx context.Context, name string) (*jidokav1.Automation, error) {
	automations, err := a.automationMessages(ctx)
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
