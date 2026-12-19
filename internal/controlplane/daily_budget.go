package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

var errConfigProjectDailyBudget = errors.New("this repository is listed in config.yaml; set daily_budget under projects there")

// dailyBudgets is what job's project and the automation that started it may
// spend in a UTC day. As with caps, config.yaml decides for the repositories it
// lists, and Settings for those added in the web app. An automation that no
// longer exists has no daily budget.
func (s *Server) dailyBudgets(ctx context.Context, job jobstore.Job) (project, automation *runnerv1.Budget, err error) {
	if project, err = s.projectDailyBudget(ctx, job.Repo); err != nil {
		return nil, nil, err
	}
	name, scheduled := strings.CutPrefix(job.Source, "schedule:")
	if !scheduled || s.schedule == nil {
		return project, nil, nil
	}
	found, err := s.schedule.Automation(ctx, name)
	if errors.Is(err, jobstore.ErrNotFound) {
		return project, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return project, found.DailyBudget, nil
}

func (s *Server) projectDailyBudget(ctx context.Context, repository string) (*runnerv1.Budget, error) {
	cfg := s.state().config
	same := func(name string) bool { return strings.EqualFold(name, repository) }
	listed := cfg.Repositories()
	if index := slices.IndexFunc(listed, same); index >= 0 {
		return cfg.Projects[listed[index]].DailyBudget, nil
	}
	added, err := s.factoryStore.Projects(ctx)
	if err != nil {
		return nil, err
	}
	for _, project := range added {
		if same(project.Repo) {
			return project.DailyBudget, nil
		}
	}
	return nil, nil
}

func (a setupAPI) SetProjectDailyBudget(ctx context.Context, request *connect.Request[jidokav1.SetProjectDailyBudgetRequest]) (*connect.Response[jidokav1.SetProjectDailyBudgetResponse], error) {
	s := a.server
	repository := request.Msg.Repository
	budget, err := budgetFromAPI("daily_budget", request.Msg.DailyBudget)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(s.intake.ConfigRepositories(), func(listed string) bool { return strings.EqualFold(listed, repository) }) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errConfigProjectDailyBudget)
	}
	found, err := s.factoryStore.SetProjectDailyBudget(ctx, repository, budget)
	if err != nil {
		return nil, apiError(err)
	}
	if !found {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("%s is not a project", repository))
	}
	setup, err := s.setup(ctx, false)
	if err != nil {
		return nil, apiError(err)
	}
	return connect.NewResponse(&jidokav1.SetProjectDailyBudgetResponse{Setup: setup}), nil
}

// budgetFromAPI reads a budget a request gives, named as where. Unset is none;
// one that sets no unit, or a unit below zero, is an invalid argument.
func budgetFromAPI(where string, given *jidokav1.Budget) (*runnerv1.Budget, error) {
	if given == nil {
		return nil, nil
	}
	budget := &runnerv1.Budget{Tokens: given.Tokens, USD: given.Usd}
	if budget.IsZero() {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s: give tokens, usd or both, or leave it unset", where))
	}
	if err := budget.Validate(); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s: %w", where, err))
	}
	return budget, nil
}

func budgetToAPI(budget *runnerv1.Budget) *jidokav1.Budget {
	if budget.IsZero() {
		return nil
	}
	return &jidokav1.Budget{Tokens: budget.Tokens, Usd: budget.USD}
}
