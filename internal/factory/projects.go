package factory

import (
	"context"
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
