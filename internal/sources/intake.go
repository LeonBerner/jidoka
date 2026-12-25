package sources

import (
	"context"
	"errors"
	"fmt"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/factory/live"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

const maxRequestIDBytes = 200

var ErrInvalidRequest = errors.New("invalid request")

type AssignRequest struct {
	Key         string
	Repo        string
	BaseBranch  string
	Pipeline    string
	IssueNumber int
	Title       string
	Inputs      map[string]string
	contract.Override
	RunsOn  []string
	ActsFor jobs.ActsFor
}

type Intake struct {
	Live         live.Reader
	Orchestrator orchestrator.Orchestrator
	Store        *jobstore.Store
	Runs         *runstore.Store
	FactoryStore *factory.Store
	// Only Fork asks Access, because the orchestrator checks who may start a job.
	Access interface {
		Writable(ctx context.Context, id string, actsFor jobs.ActsFor, action string) (jobstore.Job, error)
	}
}

func invalid(format string, arguments ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidRequest, fmt.Sprintf(format, arguments...))
}

func issueText(issue forge.Issue, number int, link, author, request string) string {
	return fmt.Sprintf("%s\n\n%s\n\nIssue #%d: %s\n\nRequest from %s:\n%s", issue.Title, issue.Body, number, link, author, request)
}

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

func (i *Intake) Connected(ctx context.Context) ([]string, error) {
	projects, err := i.Live.Settings().AllProjects(ctx, i.FactoryStore)
	return projects.Names(), err
}

// A repeated key, or an issue that already has an active job, returns the
// existing job. The bool reports whether this call created it.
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
	override := contract.TrimOverride(request.Override)
	if err := contract.ValidateOverride(override); err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
	runsOn, err := runnerv1.NormalizeLabels(request.RunsOn)
	if err != nil {
		return jobstore.Job{}, false, invalid("runs_on: %v", err)
	}
	key := "api:" + request.Key
	selected := strings.TrimSpace(request.Pipeline)
	now := i.Live.Settings()
	if selected == "" {
		selected = now.DefaultPipeline
	}
	var resolvedVars map[string]string
	if pipeline, ok := now.Pipeline(selected); ok {
		if resolvedVars, err = pipeline.ResolveVars(request.Inputs); err != nil {
			return jobstore.Job{}, false, invalid("%v", err)
		}
		if err := pipeline.CheckOverride(override); err != nil {
			return jobstore.Job{}, false, invalid("%v", err)
		}
	} else if request.Pipeline != "" {
		return jobstore.Job{}, false, invalid("pipeline %q does not exist", selected)
	}
	if existing, found, err := i.existing(ctx, key, repository, request.IssueNumber); err != nil || found {
		return existing, false, err
	}
	host, repo, err := now.Forges.Resolve(repository)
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
		Override:    override,
		RunsOn:      runsOn,
		Vars:        resolvedVars,
		CreatedBy:   by,
		ActsFor:     request.ActsFor,
		SourceKey:   key,
	})
}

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
