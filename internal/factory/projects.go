package factory

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory/internal/sqlitedb"
)

type Project struct {
	Repo    string
	AddedBy string
	AddedAt time.Time
	// Listed is true for a project of config.yaml, which only that file changes.
	Listed bool
	config.Project
}

// Projects are the projects of config.yaml, and then the ones that the web app added.
type Projects []Project

func ListedProjects(repos []string, settings map[string]config.Project) Projects {
	listed := make(Projects, len(repos))
	for index, repo := range repos {
		listed[index] = Project{Repo: repo, Listed: true, Project: settings[repo]}
	}
	return listed
}

// With adds the projects of the web app. The file wins for a repository that both have.
func (p Projects) With(added []Project) Projects {
	merged := slices.Clone(p)
	for _, project := range added {
		if _, found := p.Of(project.Repo); !found {
			merged = append(merged, project)
		}
	}
	return merged
}

func (p Projects) Of(repo string) (Project, bool) {
	for _, project := range p {
		if strings.EqualFold(project.Repo, repo) {
			return project, true
		}
	}
	return Project{}, false
}

func (p Projects) Names() []string {
	names := make([]string, len(p))
	for index, project := range p {
		names[index] = project.Repo
	}
	return names
}

// UsersOf lists the projects whose home repository is repo.
func (p Projects) UsersOf(repo string) []string {
	var users []string
	for _, project := range p {
		if project.Home != "" && strings.EqualFold(project.Home, repo) {
			users = append(users, project.Repo)
		}
	}
	slices.Sort(users)
	return users
}

func (p Projects) CheckHomes() error {
	homes := map[string]string{}
	for _, project := range p {
		if project.Home != "" {
			homes[project.Repo] = project.Home
		}
	}
	return config.CheckHomes(homes, p.Names())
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
		project := Project{Repo: row.Repo, AddedBy: row.AddedBy, Project: config.Project{Home: row.Home, AutoMerge: row.AutoMerge != 0}}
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
	return s.changeProjects(ctx, repo, check, func(queries queries, projects []Project, index int) ([]Project, error) {
		_, err := queries.DeleteProject(ctx, repo)
		return slices.Delete(projects, index, index+1), err
	})
}

// UpdateProject reports whether the web app added the repository.
func (s *Store) UpdateProject(ctx context.Context, repo string, change func(*config.Project) error, check func(next []Project) error) (bool, error) {
	return s.changeProjects(ctx, repo, check, func(queries queries, projects []Project, index int) ([]Project, error) {
		project := &projects[index]
		if err := change(&project.Project); err != nil {
			return nil, err
		}
		budget, err := encodeBudget("daily_budget", project.DailyBudget)
		if err != nil {
			return nil, err
		}
		stored := sqlitedb.UpdateProjectParams{Repo: project.Repo, Home: project.Home, DailyBudget: budget}
		if project.MaxRunningJobs != nil {
			stored.MaxRunningJobs = sql.NullInt64{Int64: int64(*project.MaxRunningJobs), Valid: true}
		}
		if project.AutoMerge {
			stored.AutoMerge = 1
		}
		return projects, queries.UpdateProject(ctx, stored)
	})
}

// changeProjects runs two changes one after the other, so neither can pass its
// check on what the other is about to change.
func (s *Store) changeProjects(ctx context.Context, repo string, check func([]Project) error, change func(queries queries, projects []Project, index int) ([]Project, error)) (bool, error) {
	found := false
	err := s.db.InTx(ctx, func(tx *sql.Tx) error {
		queries := s.bind(tx)
		if err := queries.LockProjects(ctx); err != nil {
			return err
		}
		projects, err := listProjects(ctx, queries)
		if err != nil {
			return err
		}
		index := slices.IndexFunc(projects, func(project Project) bool { return strings.EqualFold(project.Repo, repo) })
		if index < 0 {
			return nil
		}
		found = true
		next, err := change(queries, projects, index)
		if err != nil {
			return err
		}
		return check(next)
	})
	return found && err == nil, err
}
