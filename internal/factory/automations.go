package factory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory/internal/sqlitedb"
	"github.com/LeonBerner/jidoka/internal/harness"
)

// SavedAutomation is an automation created in the web app or API. Automations
// in factory/automations/*.md live on disk and are Automation values.
type SavedAutomation struct {
	Name       string `json:"name"`
	Repo       string `json:"repo"`
	BaseBranch string `json:"base_branch,omitempty"`
	Pipeline   string `json:"pipeline"`
	Prompt     string `json:"prompt"`
	Schedule   string `json:"schedule,omitempty"`
	Timezone   string `json:"timezone,omitempty"`
	harness.Override
	RunsOn []string          `json:"runs_on,omitempty"`
	Vars   map[string]string `json:"vars,omitempty"`
	// Budget and DailyBudget are as on Automation.
	Budget      *runnerv1.Budget `json:"budget,omitempty"`
	DailyBudget *runnerv1.Budget `json:"daily_budget,omitempty"`
	// CreatedBy is the ID of the user the automation acts for. That is the
	// person who saved it, or the owner of the token they saved it with. It is empty
	// for one saved with a token made on the host.
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func savedAutomation(row sqlitedb.Automation) (SavedAutomation, error) {
	a := SavedAutomation{
		Name:       row.Name,
		Repo:       row.Repo,
		BaseBranch: row.BaseBranch,
		Pipeline:   row.Pipeline,
		Prompt:     row.Prompt,
		Schedule:   row.Schedule,
		Timezone:   row.Timezone,
		Override:   harness.Override{Harness: row.Harness, Model: row.Model, Effort: row.Effort, Advisor: row.Advisor},
		RunsOn:     splitLabels(row.RunsOn),
		CreatedBy:  row.CreatedBy,
	}
	var err error
	if a.Vars, err = decodeVars(row.Vars); err != nil {
		return SavedAutomation{}, err
	}
	if a.Budget, err = decodeBudget(row.Budget); err != nil {
		return SavedAutomation{}, err
	}
	if a.DailyBudget, err = decodeBudget(row.DailyBudget); err != nil {
		return SavedAutomation{}, err
	}
	if at := parseStamp(row.CreatedAt); at != nil {
		a.CreatedAt = *at
	}
	if at := parseStamp(row.UpdatedAt); at != nil {
		a.UpdatedAt = *at
	}
	return a, nil
}

// storedAutomation is what the database keeps of a saved automation's
// columns that are not plain text.
type storedAutomation struct {
	runsOn, vars, budget, dailyBudget string
}

// stored checks a and returns the columns the database keeps for it.
func (a SavedAutomation) stored() (storedAutomation, error) {
	if err := runnerv1.ValidateBaseBranch(a.BaseBranch); err != nil {
		return storedAutomation{}, err
	}
	labels, err := config.NormalizeLabels(a.RunsOn)
	if err != nil {
		return storedAutomation{}, fmt.Errorf("runs_on: %w", err)
	}
	stored := storedAutomation{runsOn: strings.Join(labels, ",")}
	if stored.vars, err = encodeVars(a.Vars); err != nil {
		return storedAutomation{}, err
	}
	if stored.budget, err = encodeBudget("budget", a.Budget); err != nil {
		return storedAutomation{}, err
	}
	if stored.dailyBudget, err = encodeBudget("daily_budget", a.DailyBudget); err != nil {
		return storedAutomation{}, err
	}
	return stored, nil
}

func (s *Store) Automations(ctx context.Context) ([]SavedAutomation, error) {
	rows, err := s.pool.ListAutomations(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]SavedAutomation, 0, len(rows))
	for _, row := range rows {
		a, err := savedAutomation(row)
		if err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, nil
}

func (s *Store) Automation(ctx context.Context, name string) (SavedAutomation, error) {
	row, err := s.pool.GetAutomation(ctx, name)
	if errors.Is(err, sql.ErrNoRows) {
		return SavedAutomation{}, ErrNotFound
	} else if err != nil {
		return SavedAutomation{}, err
	}
	return savedAutomation(row)
}

// CreateAutomation returns ErrAutomationExists when the name is taken.
func (s *Store) CreateAutomation(ctx context.Context, a SavedAutomation) (SavedAutomation, error) {
	stored, err := a.stored()
	if err != nil {
		return SavedAutomation{}, err
	}
	err = s.pool.InsertAutomation(ctx, sqlitedb.InsertAutomationParams{
		Name:        a.Name,
		Repo:        a.Repo,
		BaseBranch:  a.BaseBranch,
		Pipeline:    a.Pipeline,
		Prompt:      a.Prompt,
		Schedule:    a.Schedule,
		Timezone:    a.Timezone,
		Harness:     a.Harness,
		Model:       a.Model,
		Effort:      a.Effort,
		Advisor:     a.Advisor,
		RunsOn:      stored.runsOn,
		Vars:        stored.vars,
		Budget:      stored.budget,
		DailyBudget: stored.dailyBudget,
		CreatedBy:   a.CreatedBy,
		Now:         database.Stamp(s.now()),
	})
	if database.IsUniqueViolation(err) {
		return SavedAutomation{}, ErrAutomationExists
	} else if err != nil {
		return SavedAutomation{}, err
	}
	return s.Automation(ctx, a.Name)
}

func (s *Store) UpdateAutomation(ctx context.Context, a SavedAutomation) (SavedAutomation, error) {
	stored, err := a.stored()
	if err != nil {
		return SavedAutomation{}, err
	}
	updated, err := s.pool.UpdateAutomation(ctx, sqlitedb.UpdateAutomationParams{
		Repo:        a.Repo,
		BaseBranch:  a.BaseBranch,
		Pipeline:    a.Pipeline,
		Prompt:      a.Prompt,
		Schedule:    a.Schedule,
		Timezone:    a.Timezone,
		Harness:     a.Harness,
		Model:       a.Model,
		Effort:      a.Effort,
		Advisor:     a.Advisor,
		RunsOn:      stored.runsOn,
		Vars:        stored.vars,
		Budget:      stored.budget,
		DailyBudget: stored.dailyBudget,
		CreatedBy:   a.CreatedBy,
		UpdatedAt:   database.Stamp(s.now()),
		Name:        a.Name,
	})
	if err != nil {
		return SavedAutomation{}, err
	}
	if updated == 0 {
		return SavedAutomation{}, ErrNotFound
	}
	return s.Automation(ctx, a.Name)
}

// DeleteAutomation reports whether there was one to delete.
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
