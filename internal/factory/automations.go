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
	CreatedBy  string            `json:"created_by,omitempty"`
	CreatedAt  time.Time         `json:"created_at"`
	UpdatedAt  time.Time         `json:"updated_at"`
}

const automationColumns = `name,repo,COALESCE(base_branch,''),preset,prompt,schedule,timezone,harness,model,COALESCE(runs_on,''),COALESCE(vars,''),created_by,created_at,updated_at`

type scanner interface{ Scan(...any) error }

func scanAutomation(row scanner) (SavedAutomation, error) {
	var a SavedAutomation
	var runsOn, rawVars, created, updated string
	if err := row.Scan(&a.Name, &a.Repo, &a.BaseBranch, &a.Pipeline, &a.Prompt, &a.Schedule, &a.Timezone, &a.Harness, &a.Model, &runsOn, &rawVars, &a.CreatedBy, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return SavedAutomation{}, ErrNotFound
		}
		return SavedAutomation{}, err
	}
	a.RunsOn = splitLabels(runsOn)
	var err error
	if a.Vars, err = decodeVars(rawVars); err != nil {
		return SavedAutomation{}, err
	}
	if at, err := time.Parse(time.RFC3339Nano, created); err == nil {
		a.CreatedAt = at
	}
	if at, err := time.Parse(time.RFC3339Nano, updated); err == nil {
		a.UpdatedAt = at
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
	rows, err := s.db.Q().QueryContext(ctx, `SELECT `+automationColumns+` FROM automations ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []SavedAutomation{}
	for rows.Next() {
		a, err := scanAutomation(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}

// Automation returns one UI-managed automation by name.
func (s *Store) Automation(ctx context.Context, name string) (SavedAutomation, error) {
	return scanAutomation(s.db.Q().QueryRowContext(ctx, `SELECT `+automationColumns+` FROM automations WHERE name=?`, name))
}

// CreateAutomation saves a new UI-managed automation. It returns
// ErrAutomationExists when an automation with the same name already exists.
func (s *Store) CreateAutomation(ctx context.Context, a SavedAutomation) (SavedAutomation, error) {
	runsOn, vars, err := a.stored()
	if err != nil {
		return SavedAutomation{}, err
	}
	now := database.Stamp(s.now())
	_, err = s.db.Q().ExecContext(ctx,
		`INSERT INTO automations(name,repo,base_branch,preset,prompt,schedule,timezone,harness,model,runs_on,vars,created_by,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		a.Name, a.Repo, a.BaseBranch, a.Pipeline, a.Prompt, a.Schedule, a.Timezone, a.Harness, a.Model, runsOn, vars, a.CreatedBy, now, now)
	if err != nil {
		if database.IsUniqueViolation(err) {
			return SavedAutomation{}, ErrAutomationExists
		}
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
	now := database.Stamp(s.now())
	result, err := s.db.Q().ExecContext(ctx,
		`UPDATE automations SET repo=?,base_branch=?,preset=?,prompt=?,schedule=?,timezone=?,harness=?,model=?,runs_on=?,vars=?,updated_at=? WHERE name=?`,
		a.Repo, a.BaseBranch, a.Pipeline, a.Prompt, a.Schedule, a.Timezone, a.Harness, a.Model, runsOn, vars, now, a.Name)
	if err != nil {
		return SavedAutomation{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return SavedAutomation{}, err
	}
	if affected == 0 {
		return SavedAutomation{}, ErrNotFound
	}
	return s.Automation(ctx, a.Name)
}

// DeleteAutomation deletes a UI-managed automation by name. It reports whether
// a row was removed.
func (s *Store) DeleteAutomation(ctx context.Context, name string) (bool, error) {
	result, err := s.db.Q().ExecContext(ctx, `DELETE FROM automations WHERE name=?`, name)
	if err != nil {
		return false, err
	}
	removed, err := result.RowsAffected()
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
