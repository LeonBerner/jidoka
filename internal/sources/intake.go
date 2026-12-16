package sources

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

const maxRequestIDBytes = 200

// ErrInvalidRequest means the caller must change the request to succeed.
var ErrInvalidRequest = errors.New("invalid request")

// AssignRequest starts a job on an issue of a connected repository.
type AssignRequest struct {
	Key         string
	Repo        string
	BaseBranch  string
	Pipeline    string
	IssueNumber int
	// Title names the job. It is the issue's title when empty.
	Title   string
	Inputs  map[string]string
	Harness string
	Model   string
	RunsOn  []string
	// ActsFor is who the job acts for.
	ActsFor jobs.ActsFor
}

// Intake is the one way the Assign box, the run API and schedules create jobs.
type Intake struct {
	// Forges read the issues a request names.
	Forges forge.Forges
	// Orchestrator starts the jobs.
	Orchestrator orchestrator.Orchestrator
	Store        *jobstore.Store
	// Runs says which commit each job started from, for an eval.
	Runs *runstore.Store
	// FactoryStore holds the repositories added in the web app.
	FactoryStore    *factory.Store
	DefaultPipeline string
	Repositories    []string
	// Pipelines looks up a pipeline by name.
	Pipelines func(name string) (factory.Pipeline, bool)
	mu        sync.RWMutex
}

// Update replaces the reloadable intake settings atomically.
func (i *Intake) Update(defaultPipeline string, repositories []string, pipelines func(name string) (factory.Pipeline, bool)) {
	i.mu.Lock()
	i.DefaultPipeline = defaultPipeline
	i.Repositories = slices.Clone(repositories)
	i.Pipelines = pipelines
	i.mu.Unlock()
}

// SetForges replaces the forges issues are read from.
func (i *Intake) SetForges(forges forge.Forges) {
	i.mu.Lock()
	i.Forges = forges
	i.mu.Unlock()
}

func (i *Intake) forges() forge.Forges {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.Forges
}

// ConfigRepositories returns a copy of the repositories listed in config.yaml.
func (i *Intake) ConfigRepositories() []string {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return slices.Clone(i.Repositories)
}

func (i *Intake) pipelineConfig() (string, func(name string) (factory.Pipeline, bool)) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.DefaultPipeline, i.Pipelines
}

func invalid(format string, arguments ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidRequest, fmt.Sprintf(format, arguments...))
}

// issueText is the prompt of a job made from an issue: the issue, where it
// is, as a tracker's prompt names it, and the request.
func issueText(issue forge.Issue, number int, link, author, request string) string {
	return fmt.Sprintf("%s\n\n%s\n\nIssue #%d: %s\n\nRequest from %s:\n%s", issue.Title, issue.Body, number, link, author, request)
}

// repository finds a connected repository by name, in any case: one listed in
// config.yaml, or one added in the web app.
func (i *Intake) repository(ctx context.Context, name string) (string, bool, error) {
	repositories, err := i.Connected(ctx)
	if err != nil {
		return "", false, err
	}
	for _, repository := range repositories {
		if strings.EqualFold(repository, name) {
			return repository, true, nil
		}
	}
	return "", false, nil
}

// Connected lists the repositories Jidoka works on: the ones in
// config.yaml, then the ones added in the web app.
func (i *Intake) Connected(ctx context.Context) ([]string, error) {
	repositories := i.ConfigRepositories()
	projects, err := i.FactoryStore.Projects(ctx)
	if err != nil {
		return nil, err
	}
	for _, project := range projects {
		if !slices.ContainsFunc(repositories, func(listed string) bool { return strings.EqualFold(listed, project.Repo) }) {
			repositories = append(repositories, project.Repo)
		}
	}
	return repositories, nil
}

// Assign returns the job for an issue. A repeated key, or an issue that already
// has an active job, returns the existing one. The bool reports whether this
// call created it.
func (i *Intake) Assign(ctx context.Context, request AssignRequest, by string) (jobstore.Job, bool, error) {
	if request.Key == "" || len(request.Key) > maxRequestIDBytes {
		return jobstore.Job{}, false, invalid("key is required and at most %d bytes", maxRequestIDBytes)
	}
	if err := runnerv1.ValidateBaseBranch(request.BaseBranch); err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
	repository, connected, err := i.repository(ctx, request.Repo)
	if err != nil {
		return jobstore.Job{}, false, err
	}
	if !connected {
		return jobstore.Job{}, false, invalid("repository %q is not connected", request.Repo)
	}
	if request.IssueNumber <= 0 {
		return jobstore.Job{}, false, invalid("issue_number must be positive")
	}
	harnessName := strings.TrimSpace(request.Harness)
	if err := harness.ValidateOverride(harnessName); err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
	if err := harness.ValidateModel(strings.TrimSpace(request.Model)); err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
	runsOn, err := config.NormalizeLabels(request.RunsOn)
	if err != nil {
		return jobstore.Job{}, false, invalid("runs_on: %v", err)
	}
	key := "api:" + request.Key
	selected := strings.TrimSpace(request.Pipeline)
	defaultPipeline, pipelines := i.pipelineConfig()
	if selected == "" {
		selected = defaultPipeline
	}
	var resolvedVars map[string]string
	if pipelines != nil {
		if pipeline, ok := pipelines(selected); ok {
			if resolvedVars, err = pipeline.ResolveVars(request.Inputs); err != nil {
				return jobstore.Job{}, false, invalid("%v", err)
			}
		} else if request.Pipeline != "" {
			return jobstore.Job{}, false, invalid("pipeline %q does not exist", selected)
		}
	} else if request.Pipeline != "" {
		return jobstore.Job{}, false, invalid("pipeline %q does not exist", selected)
	}
	if existing, found, err := i.existing(ctx, key, repository, request.IssueNumber); err != nil || found {
		return existing, false, err
	}
	host, repo, err := i.forges().Resolve(repository)
	if err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
	issue, err := host.Issue(ctx, repo, request.IssueNumber)
	if forge.IsNotFound(err) {
		return jobstore.Job{}, false, invalid("%s has no issue %d", repository, request.IssueNumber)
	}
	if err != nil {
		return jobstore.Job{}, false, err
	}
	if issue.IsPR {
		return jobstore.Job{}, false, invalid("%d is a pull request, not an issue", request.IssueNumber)
	}
	jobTitle := title(request.Title)
	if jobTitle == "" {
		jobTitle = issue.Title
	}
	link := host.IssueURL(repo, request.IssueNumber)
	return i.Orchestrator.Start(ctx, jobstore.NewJob{
		Source:      "api",
		Origin:      jobstore.OriginAPI,
		SourceURL:   link,
		Repo:        repository,
		BaseBranch:  request.BaseBranch,
		IssueNumber: request.IssueNumber,
		Title:       jobTitle,
		Body:        issueText(issue, request.IssueNumber, link, by, "Work on this issue."),
		Agent:       selected,
		Harness:     harnessName,
		Model:       strings.TrimSpace(request.Model),
		RunsOn:      runsOn,
		Vars:        resolvedVars,
		CreatedBy:   by,
		ActsFor:     request.ActsFor,
		SourceKey:   key,
	})
}

// existing finds a job before reading GitHub, so a retry costs no GitHub call.
func (i *Intake) existing(ctx context.Context, key, repository string, issue int) (jobstore.Job, bool, error) {
	job, err := i.Store.JobBySourceKey(ctx, key)
	if err == nil {
		return job, true, nil
	}
	if !errors.Is(err, jobstore.ErrNotFound) {
		return jobstore.Job{}, false, err
	}
	job, err = i.Store.ActiveJobFor(ctx, repository, issue)
	if errors.Is(err, jobstore.ErrNotFound) {
		return jobstore.Job{}, false, nil
	}
	return job, err == nil, err
}
