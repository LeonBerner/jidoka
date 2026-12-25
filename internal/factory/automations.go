package factory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory/internal/sqlitedb"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func automationOf(row sqlitedb.Automation) (Automation, error) {
	a := Automation{
		Name:       row.Name,
		Repo:       row.Repo,
		BaseBranch: row.BaseBranch,
		Pipeline:   row.Pipeline,
		Prompt:     row.Prompt,
		Schedule:   row.Schedule,
		Timezone:   row.Timezone,
		RunsOn:     splitLabels(row.RunsOn),
		Saved:      true,
		CreatedBy:  row.CreatedBy,
	}
	var err error
	if a.AgentOptions, err = contract.DecodeAgentOptions(row.AgentOptions); err != nil {
		return Automation{}, err
	}
	if a.Vars, err = decodeVars(row.Vars); err != nil {
		return Automation{}, err
	}
	if a.Budget, err = decodeBudget(row.Budget); err != nil {
		return Automation{}, err
	}
	if a.DailyBudget, err = decodeBudget(row.DailyBudget); err != nil {
		return Automation{}, err
	}
	return a, nil
}

func (a Automation) row(now time.Time) (sqlitedb.InsertAutomationParams, error) {
	a, err := a.Check()
	if err != nil {
		return sqlitedb.InsertAutomationParams{}, err
	}
	row := sqlitedb.InsertAutomationParams{
		Name:       a.Name,
		Repo:       a.Repo,
		BaseBranch: a.BaseBranch,
		Pipeline:   a.Pipeline,
		Prompt:     a.Prompt,
		Schedule:   a.Schedule,
		Timezone:   a.Timezone,
		RunsOn:     strings.Join(a.RunsOn, ","),
		CreatedBy:  a.CreatedBy,
		UpdatedAt:  database.Stamp(now),
	}
	if row.AgentOptions, err = contract.EncodeAgentOptions(a.AgentOptions); err != nil {
		return sqlitedb.InsertAutomationParams{}, err
	}
	if row.Vars, err = encodeVars(a.Vars); err != nil {
		return sqlitedb.InsertAutomationParams{}, err
	}
	if row.Budget, err = encodeBudget("budget", a.Budget); err != nil {
		return sqlitedb.InsertAutomationParams{}, err
	}
	if row.DailyBudget, err = encodeBudget("daily_budget", a.DailyBudget); err != nil {
		return sqlitedb.InsertAutomationParams{}, err
	}
	return row, nil
}

func (s *Store) Automations(ctx context.Context) ([]Automation, error) {
	rows, err := s.pool.ListAutomations(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]Automation, 0, len(rows))
	for _, row := range rows {
		a, err := automationOf(row)
		if err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, nil
}

func (s *Store) Automation(ctx context.Context, name string) (Automation, error) {
	row, err := s.pool.GetAutomation(ctx, name)
	if errors.Is(err, sql.ErrNoRows) {
		return Automation{}, ErrNotFound
	} else if err != nil {
		return Automation{}, err
	}
	return automationOf(row)
}

// CreateAutomation returns ErrAutomationExists when the name is taken.
func (s *Store) CreateAutomation(ctx context.Context, a Automation) (Automation, error) {
	row, err := a.row(s.now())
	if err != nil {
		return Automation{}, err
	}
	err = s.pool.InsertAutomation(ctx, row)
	if database.IsUniqueViolation(err) {
		return Automation{}, ErrAutomationExists
	} else if err != nil {
		return Automation{}, err
	}
	return s.Automation(ctx, a.Name)
}

func (s *Store) UpdateAutomation(ctx context.Context, a Automation) (Automation, error) {
	row, err := a.row(s.now())
	if err != nil {
		return Automation{}, err
	}
	updated, err := s.pool.UpdateAutomation(ctx, sqlitedb.UpdateAutomationParams(row))
	if err != nil {
		return Automation{}, err
	}
	if updated == 0 {
		return Automation{}, ErrNotFound
	}
	return s.Automation(ctx, a.Name)
}

func (s *Store) DeleteAutomation(ctx context.Context, name string) (bool, error) {
	removed, err := s.pool.DeleteAutomation(ctx, name)
	return removed > 0, err
}

func splitLabels(raw string) []string {
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ",")
}

func encodeVars(vars map[string]string) (string, error) {
	if len(vars) == 0 {
		return "", nil
	}
	encoded, err := json.Marshal(vars)
	if err != nil {
		return "", fmt.Errorf("encode vars: %w", err)
	}
	return string(encoded), nil
}

func decodeVars(raw string) (map[string]string, error) {
	if raw == "" {
		return nil, nil
	}
	var vars map[string]string
	if err := json.Unmarshal([]byte(raw), &vars); err != nil {
		return nil, fmt.Errorf("decode stored vars: %w", err)
	}
	if len(vars) == 0 {
		return nil, nil
	}
	return vars, nil
}
