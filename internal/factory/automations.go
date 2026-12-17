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
)

// SavedAutomation is an automation created in the web app or API. Automations
// in factory/automations/*.md live on disk and are Automation values.
type SavedAutomation struct {
	Name       string            `json:"name"`
	Repo       string            `json:"repo"`
	BaseBranch string            `json:"base_branch,omitempty"`
	Pipeline   string            `json:"pipeline"`
	Prompt     string            `json:"prompt"`
	Schedule   string            `json:"schedule,omitempty"`
	Timezone   string            `json:"timezone,omitempty"`
	Harness    string            `json:"harness,omitempty"`
	Model      string            `json:"model,omitempty"`
	RunsOn     []string          `json:"runs_on,omitempty"`
	Vars       map[string]string `json:"vars,omitempty"`
	// CreatedBy is the ID of the user the automation acts for: the person
	// who saved it, or the owner of the token they saved it with. It is empty
	// for one saved with a token made on the host.
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// savedAutomation reads an automation as the database keeps it.
func savedAutomation(row sqlitedb.Automation) (SavedAutomation, error) {
	a := SavedAutomation{
		Name:       row.Name,
		Repo:       row.Repo,
		BaseBranch: row.BaseBranch,
		Pipeline:   row.Pipeline,
		Prompt:     row.Prompt,
		Schedule:   row.Schedule,
		Timezone:   row.Timezone,
		Harness:    row.Harness,
		Model:      row.Model,
		RunsOn:     splitLabels(row.RunsOn),
		CreatedBy:  row.CreatedBy,
	}
	var err error
	if a.Vars, err = decodeVars(row.Vars); err != nil {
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

// stored checks a and returns its runs_on and vars as the database keeps them.
func (a SavedAutomation) stored() (runsOn, vars string, err error) {
	if err := runnerv1.ValidateBaseBranch(a.BaseBranch); err != nil {
		return "", "", err
	}
	labels, err := config.NormalizeLabels(a.RunsOn)
	if err != nil {
		return "", "", fmt.Errorf("runs_on: %w", err)
	}
	vars, err = encodeVars(a.Vars)
	if err != nil {
		return "", "", err
	}
	return strings.Join(labels, ","), vars, nil
}

// Automations lists the UI-managed automations, ordered by name.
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

// Automation returns one UI-managed automation by name.
func (s *Store) Automation(ctx context.Context, name string) (SavedAutomation, error) {
	row, err := s.pool.GetAutomation(ctx, name)
	if errors.Is(err, sql.ErrNoRows) {
		return SavedAutomation{}, ErrNotFound
	} else if err != nil {
		return SavedAutomation{}, err
	}
	return savedAutomation(row)
}

// CreateAutomation saves a new UI-managed automation. It returns
// ErrAutomationExists when an automation with the same name already exists.
func (s *Store) CreateAutomation(ctx context.Context, a SavedAutomation) (SavedAutomation, error) {
	runsOn, vars, err := a.stored()
	if err != nil {
		return SavedAutomation{}, err
	}
	err = s.pool.InsertAutomation(ctx, sqlitedb.InsertAutomationParams{
		Name:       a.Name,
		Repo:       a.Repo,
		BaseBranch: a.BaseBranch,
		Pipeline:   a.Pipeline,
		Prompt:     a.Prompt,
		Schedule:   a.Schedule,
		Timezone:   a.Timezone,
		Harness:    a.Harness,
		Model:      a.Model,
		RunsOn:     runsOn,
		Vars:       vars,
		CreatedBy:  a.CreatedBy,
		Now:        database.Stamp(s.now()),
	})
	if database.IsUniqueViolation(err) {
		return SavedAutomation{}, ErrAutomationExists
	} else if err != nil {
		return SavedAutomation{}, err
	}
	return s.Automation(ctx, a.Name)
}

// UpdateAutomation updates an existing UI-managed automation by name.
func (s *Store) UpdateAutomation(ctx context.Context, a SavedAutomation) (SavedAutomation, error) {
	runsOn, vars, err := a.stored()
	if err != nil {
		return SavedAutomation{}, err
	}
	updated, err := s.pool.UpdateAutomation(ctx, sqlitedb.UpdateAutomationParams{
		Repo:       a.Repo,
		BaseBranch: a.BaseBranch,
		Pipeline:   a.Pipeline,
		Prompt:     a.Prompt,
		Schedule:   a.Schedule,
		Timezone:   a.Timezone,
		Harness:    a.Harness,
		Model:      a.Model,
		RunsOn:     runsOn,
		Vars:       vars,
		CreatedBy:  a.CreatedBy,
		UpdatedAt:  database.Stamp(s.now()),
		Name:       a.Name,
	})
	if err != nil {
		return SavedAutomation{}, err
	}
	if updated == 0 {
		return SavedAutomation{}, ErrNotFound
	}
	return s.Automation(ctx, a.Name)
}

// DeleteAutomation deletes a UI-managed automation by name. It reports whether
// a row was removed.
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
