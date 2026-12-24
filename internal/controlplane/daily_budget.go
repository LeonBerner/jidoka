package controlplane

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func (s *Server) dailyBudgets(ctx context.Context, job jobstore.Job) (project, automation *runnerv1.Budget, err error) {
	projects, err := s.projects(ctx)
	if err != nil {
		return nil, nil, err
	}
	of, _ := projects.Of(job.Repo)
	project = of.DailyBudget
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
