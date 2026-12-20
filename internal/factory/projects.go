package factory

import (
	"context"
	"database/sql"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory/internal/sqlitedb"
)

type Project struct {
	Repo           string    `json:"repo"`
	AddedBy        string    `json:"added_by"`
	AddedAt        time.Time `json:"added_at"`
	MaxRunningJobs *int      `json:"max_running_jobs,omitempty"`
	Home           string    `json:"home,omitempty"`
	AutoMerge      bool      `json:"auto_merge,omitempty"`
	// DailyBudget is for a UTC day.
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

func (s *Store) AddProject(ctx context.Context, repo, by string) error {
	return s.pool.InsertProject(ctx, sqlitedb.InsertProjectParams{Repo: repo, AddedBy: by, AddedAt: database.Stamp(s.now())})
}

func (s *Store) RemoveProject(ctx context.Context, repo string, check func(left []Project) error) (bool, error) {
	return s.changeProjects(ctx, check, func(queries queries) (int64, error) { return queries.DeleteProject(ctx, repo) })
}

// SetProjectHome reports whether the web app added the repository.
func (s *Store) SetProjectHome(ctx context.Context, repo, home string, check func(next []Project) error) (bool, error) {
	return s.changeProjects(ctx, check, func(queries queries) (int64, error) {
		return queries.SetProjectHome(ctx, sqlitedb.SetProjectHomeParams{Home: home, Repo: repo})
	})
}

// changeProjects runs two changes one after the other, so neither can pass its
// check on what the other is about to change.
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

// SetProjectCap reports whether the web app added the repository.
func (s *Store) SetProjectCap(ctx context.Context, repo string, limit *int) (bool, error) {
	var stored sql.NullInt64
	if limit != nil {
		stored = sql.NullInt64{Int64: int64(*limit), Valid: true}
	}
	changed, err := s.pool.SetProjectCap(ctx, sqlitedb.SetProjectCapParams{MaxRunningJobs: stored, Repo: repo})
	return changed > 0, err
}

// SetProjectDailyBudget reports whether the web app added the repository.
func (s *Store) SetProjectDailyBudget(ctx context.Context, repo string, budget *runnerv1.Budget) (bool, error) {
	stored, err := encodeBudget("daily_budget", budget)
	if err != nil {
		return false, err
	}
	changed, err := s.pool.SetProjectDailyBudget(ctx, sqlitedb.SetProjectDailyBudgetParams{DailyBudget: stored, Repo: repo})
	return changed > 0, err
}

// SetProjectAutoMerge reports whether the web app added the repository.
func (s *Store) SetProjectAutoMerge(ctx context.Context, repo string, on bool) (bool, error) {
	var stored int64
	if on {
		stored = 1
	}
	changed, err := s.pool.SetProjectAutoMerge(ctx, sqlitedb.SetProjectAutoMergeParams{AutoMerge: stored, Repo: repo})
	return changed > 0, err
}
