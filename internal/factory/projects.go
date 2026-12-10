package factory

import (
	"context"
	"database/sql"
	"time"

	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory/internal/sqlitedb"
)

// Project is a repository someone added in the web app. Repositories in
// config.yaml are projects too, but they live in the file, not here.
type Project struct {
	Repo    string    `json:"repo"`
	AddedBy string    `json:"added_by"`
	AddedAt time.Time `json:"added_at"`
	// MaxRunningJobs is how many of the project's jobs may run at once. Nil
	// lets any number.
	MaxRunningJobs *int `json:"max_running_jobs,omitempty"`
}

// Projects lists the repositories added in the web app, by name.
func (s *Store) Projects(ctx context.Context) ([]Project, error) {
	rows, err := s.pool.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	projects := make([]Project, 0, len(rows))
	for _, row := range rows {
		project := Project{Repo: row.Repo, AddedBy: row.AddedBy}
		if at := parseStamp(row.AddedAt); at != nil {
			project.AddedAt = *at
		}
		if row.MaxRunningJobs.Valid {
			limit := int(row.MaxRunningJobs.Int64)
			project.MaxRunningJobs = &limit
		}
		projects = append(projects, project)
	}
	return projects, nil
}

// AddProject adds a repository. Adding one that is already there does nothing.
func (s *Store) AddProject(ctx context.Context, repo, by string) error {
	return s.pool.InsertProject(ctx, sqlitedb.InsertProjectParams{Repo: repo, AddedBy: by, AddedAt: database.Stamp(s.now())})
}

// RemoveProject removes a repository added in the web app. It reports whether
// there was one to remove.
func (s *Store) RemoveProject(ctx context.Context, repo string) (bool, error) {
	removed, err := s.pool.DeleteProject(ctx, repo)
	return removed > 0, err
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
