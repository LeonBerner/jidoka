package factory

import (
	"context"
	"database/sql"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory/internal/sqlitedb"
)

// Project is a repository someone added in the web app. Repositories in
// config.yaml are projects too, but they live in the file, not here.
type Project struct {
	Repo    string    `json:"repo"`
	AddedBy string    `json:"added_by"`
	AddedAt time.Time `json:"added_at"`
	// MaxRunningJobs is nil when any number may run at once.
	MaxRunningJobs *int `json:"max_running_jobs,omitempty"`
	// Home is the project's home repository, and empty when it has none.
	Home string `json:"home,omitempty"`
	// AutoMerge is false in observe mode, where every project starts.
	AutoMerge bool `json:"auto_merge,omitempty"`
	// DailyBudget caps what the project's runs may spend in a UTC day. Nil
	// caps nothing.
	DailyBudget *runnerv1.Budget `json:"daily_budget,omitempty"`
}

func (s *Store) Projects(ctx context.Context) ([]Project, error) {
	return listProjects(ctx, s.pool)
}

func listProjects(ctx context.Context, queries queries) ([]Project, error) {
	rows, err := queries.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	projects := make([]Project, 0, len(rows))
	for _, row := range rows {
		project := Project{Repo: row.Repo, AddedBy: row.AddedBy, Home: row.Home, AutoMerge: row.AutoMerge != 0}
		if at := parseStamp(row.AddedAt); at != nil {
			project.AddedAt = *at
		}
		if row.MaxRunningJobs.Valid {
			limit := int(row.MaxRunningJobs.Int64)
			project.MaxRunningJobs = &limit
		}
		budget, err := decodeBudget(row.DailyBudget)
		if err != nil {
			return nil, err
		}
		project.DailyBudget = budget
		projects = append(projects, project)
	}
	return projects, nil
}

// Adding a repository that is already there does nothing.
func (s *Store) AddProject(ctx context.Context, repo, by string) error {
	return s.pool.InsertProject(ctx, sqlitedb.InsertProjectParams{Repo: repo, AddedBy: by, AddedAt: database.Stamp(s.now())})
}

// RemoveProject reports whether there was one to remove. An error from check,
// which gets the projects that are left, keeps the project.
func (s *Store) RemoveProject(ctx context.Context, repo string, check func(left []Project) error) (bool, error) {
	return s.changeProjects(ctx, check, func(queries queries) (int64, error) { return queries.DeleteProject(ctx, repo) })
}

// SetProjectHome sets a repository's home repository, or clears it when home
// is empty. It reports whether the web app added the repository, which is the
// only kind whose home repository is stored here. An error from check, which
// gets the projects as they would be, changes nothing.
func (s *Store) SetProjectHome(ctx context.Context, repo, home string, check func(next []Project) error) (bool, error) {
	return s.changeProjects(ctx, check, func(queries queries) (int64, error) {
		return queries.SetProjectHome(ctx, sqlitedb.SetProjectHomeParams{Home: home, Repo: repo})
	})
}

// changeProjects keeps a change only when check accepts the projects after it.
// Two changes at once run one after the other, so neither can pass its check
// on what the other is about to change.
func (s *Store) changeProjects(ctx context.Context, check func([]Project) error, change func(queries) (int64, error)) (bool, error) {
	found := false
	err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		queries := s.bind(tx)
		if err := queries.LockProjects(ctx); err != nil {
			return err
		}
		changed, err := change(queries)
		if err != nil || changed == 0 {
			return err
		}
		found = true
		projects, err := listProjects(ctx, queries)
		if err != nil {
			return err
		}
		return check(projects)
	})
	return found && err == nil, err
}

// SetProjectCap sets how many of a repository's jobs may run at once, or lets
// any number when limit is nil. It reports whether the web app added the
// repository, which is the only kind whose cap is stored here.
func (s *Store) SetProjectCap(ctx context.Context, repo string, limit *int) (bool, error) {
	var stored sql.NullInt64
	if limit != nil {
		stored = sql.NullInt64{Int64: int64(*limit), Valid: true}
	}
	changed, err := s.pool.SetProjectCap(ctx, sqlitedb.SetProjectCapParams{MaxRunningJobs: stored, Repo: repo})
	return changed > 0, err
}

// SetProjectDailyBudget sets what a repository's runs may spend in a UTC day,
// or caps nothing when budget is nil. It reports whether the web app added the
// repository, which is the only kind whose daily budget is stored here.
func (s *Store) SetProjectDailyBudget(ctx context.Context, repo string, budget *runnerv1.Budget) (bool, error) {
	stored, err := encodeBudget("daily_budget", budget)
	if err != nil {
		return false, err
	}
	changed, err := s.pool.SetProjectDailyBudget(ctx, sqlitedb.SetProjectDailyBudgetParams{DailyBudget: stored, Repo: repo})
	return changed > 0, err
}

// SetProjectAutoMerge lets the control plane merge a repository's pull
// requests, or puts the repository in observe mode. It reports whether the web
// app added the repository, which is the only kind whose setting is stored
// here.
func (s *Store) SetProjectAutoMerge(ctx context.Context, repo string, on bool) (bool, error) {
	var stored int64
	if on {
		stored = 1
	}
	changed, err := s.pool.SetProjectAutoMerge(ctx, sqlitedb.SetProjectAutoMergeParams{AutoMerge: stored, Repo: repo})
	return changed > 0, err
}
