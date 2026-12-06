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
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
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
}

// Intake is the one way the Assign box, the run API and schedules create tickets.
type Intake struct {
	// Forges read the issues a request names.
	Forges forge.Forges
	Store  *jobstore.Store
	// FactoryStore holds the repositories added in the web app.
	FactoryStore  *factory.Store
	DefaultPreset string
	Repositories  []string
	// Presets looks up a preset by name.
	Presets func(name string) (factory.Preset, bool)
	mu      sync.RWMutex
}

// Update replaces the reloadable intake settings atomically.
func (i *Intake) Update(defaultPreset string, repositories []string, presets func(name string) (factory.Preset, bool)) {
	i.mu.Lock()
	i.DefaultPreset = defaultPreset
	i.Repositories = slices.Clone(repositories)
	i.Presets = presets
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

func (i *Intake) presetConfig() (string, func(name string) (factory.Preset, bool)) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.DefaultPreset, i.Presets
}

func invalid(format string, arguments ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidRequest, fmt.Sprintf(format, arguments...))
}

func issueText(issue forge.Issue, author, request string) string {
	return fmt.Sprintf("%s\n\n%s\n\nRequest from %s:\n%s", issue.Title, issue.Body, author, request)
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
func (i *Intake) Assign(ctx context.Context, request AssignRequest, by string) (jobstore.Ticket, bool, error) {
	if request.Key == "" || len(request.Key) > maxRequestIDBytes {
		return jobstore.Ticket{}, false, invalid("key is required and at most %d bytes", maxRequestIDBytes)
	}
	if err := runnerv1.ValidateBaseBranch(request.BaseBranch); err != nil {
		return jobstore.Ticket{}, false, invalid("%v", err)
	}
	repository, connected, err := i.repository(ctx, request.Repo)
	if err != nil {
		return jobstore.Ticket{}, false, err
	}
	if !connected {
		return jobstore.Ticket{}, false, invalid("repository %q is not connected", request.Repo)
	}
	if request.IssueNumber <= 0 {
		return jobstore.Ticket{}, false, invalid("issue_number must be positive")
	}
	harnessName := strings.TrimSpace(request.Harness)
	if err := factory.ValidateHarnessOverride(harnessName); err != nil {
		return jobstore.Ticket{}, false, invalid("%v", err)
	}
	runsOn, err := config.NormalizeLabels(request.RunsOn)
	if err != nil {
		return jobstore.Ticket{}, false, invalid("runs_on: %v", err)
	}
	key := "api:" + request.Key
	selected := strings.TrimSpace(request.Pipeline)
	defaultPreset, presets := i.presetConfig()
	if selected == "" {
		selected = defaultPreset
	}
	var resolvedVars map[string]string
	if presets != nil {
		if preset, ok := presets(selected); ok {
			if resolvedVars, err = preset.ResolveVars(request.Inputs); err != nil {
				return jobstore.Ticket{}, false, invalid("%v", err)
			}
		} else if request.Pipeline != "" {
			return jobstore.Ticket{}, false, invalid("pipeline %q does not exist", selected)
		}
	} else if request.Pipeline != "" {
		return jobstore.Ticket{}, false, invalid("pipeline %q does not exist", selected)
	}
	if existing, found, err := i.existing(ctx, key, repository, request.IssueNumber); err != nil || found {
		return existing, false, err
	}
	host, repo, err := i.forges().Resolve(repository)
	if err != nil {
		return jobstore.Ticket{}, false, invalid("%v", err)
	}
	issue, err := host.Issue(ctx, repo, request.IssueNumber)
	if forge.IsNotFound(err) {
		return jobstore.Ticket{}, false, invalid("%s has no issue %d", repository, request.IssueNumber)
	}
	if err != nil {
		return jobstore.Ticket{}, false, err
	}
	if issue.IsPR {
		return jobstore.Ticket{}, false, invalid("%d is a pull request, not an issue", request.IssueNumber)
	}
	jobTitle := title(request.Title)
	if jobTitle == "" {
		jobTitle = issue.Title
	}
	return i.Store.CreateTicket(ctx, jobstore.NewTicket{
		Source:      "api",
		Origin:      jobstore.OriginAPI,
		SourceURL:   host.IssueURL(repo, request.IssueNumber),
		Repo:        repository,
		BaseBranch:  request.BaseBranch,
		IssueNumber: request.IssueNumber,
		Title:       jobTitle,
		Body:        issueText(issue, by, "Work on this issue."),
		Agent:       selected,
		Harness:     harnessName,
		Model:       strings.TrimSpace(request.Model),
		RunsOn:      runsOn,
		Vars:        resolvedVars,
		CreatedBy:   by,
		SourceKey:   key,
	})
}

// existing finds a ticket before reading GitHub, so a retry costs no GitHub call.
func (i *Intake) existing(ctx context.Context, key, repository string, issue int) (jobstore.Ticket, bool, error) {
	ticket, err := i.Store.TicketBySourceKey(ctx, key)
	if err == nil {
		return ticket, true, nil
	}
	if !errors.Is(err, jobstore.ErrNotFound) {
		return jobstore.Ticket{}, false, err
	}
	ticket, err = i.Store.ActiveTicketFor(ctx, repository, issue)
	if errors.Is(err, jobstore.ErrNotFound) {
		return jobstore.Ticket{}, false, nil
	}
	return ticket, err == nil, err
}
