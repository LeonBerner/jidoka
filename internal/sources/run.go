package sources

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

const (
	maxTitleRunes = 80
	// repoVar is the built-in repository variable required on every run request.
	repoVar = "repo"
)

// RunRequest starts a job. Any system can send one: a tracker, a schedule or curl.
type RunRequest struct {
	Key        string            `json:"key"`
	Pipeline   string            `json:"pipeline,omitempty"`
	BaseBranch string            `json:"base_branch,omitempty"`
	Vars       map[string]string `json:"vars"`
	Prompt     string            `json:"prompt"`
	// Title names the job. It is the prompt's first line when empty.
	Title   string   `json:"title,omitempty"`
	Harness string   `json:"harness,omitempty"`
	Model   string   `json:"model,omitempty"`
	RunsOn  []string `json:"runs_on,omitempty"`
	// Origin is where the request came from: jobstore.OriginWeb for the web
	// app, and jobstore.OriginAPI otherwise. The caller sets it, not the body.
	Origin string `json:"-"`
	// ActsFor is who the job acts for, which the caller sets too.
	ActsFor jobs.ActsFor `json:"-"`
}

// Run returns the job for a request. A repeated key returns the first job, so
// a caller can retry safely. The bool reports whether this call created it.
func (i *Intake) Run(ctx context.Context, request RunRequest, by string) (jobstore.Job, bool, error) {
	if request.Key == "" || len(request.Key) > maxRequestIDBytes {
		return jobstore.Job{}, false, invalid("key is required and at most %d bytes", maxRequestIDBytes)
	}
	if err := runnerv1.ValidateBaseBranch(request.BaseBranch); err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
	pipeline := strings.TrimSpace(request.Pipeline)
	harnessName := strings.TrimSpace(request.Harness)
	if err := harness.ValidateOverride(harnessName); err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
	model := strings.TrimSpace(request.Model)
	if err := harness.ValidateModel(model); err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
	runsOn, err := config.NormalizeLabels(request.RunsOn)
	if err != nil {
		return jobstore.Job{}, false, invalid("runs_on: %v", err)
	}
	origin := request.Origin
	if origin == "" {
		origin = jobstore.OriginAPI
	}
	return i.start(ctx, start{
		source:     "run",
		origin:     origin,
		key:        "run:" + request.Key,
		pipeline:   pipeline,
		repo:       request.Vars[repoVar],
		baseBranch: request.BaseBranch,
		vars:       request.Vars,
		prompt:     request.Prompt,
		title:      strings.TrimSpace(request.Title),
		harness:    harnessName,
		model:      model,
		runsOn:     runsOn,
		by:         by,
		actsFor:    request.ActsFor,
	})
}

// TriggerRequest starts a linked child job from a parent job's trigger step or
// on_merge rule. Key makes it idempotent across retries.
type TriggerRequest struct {
	Key         string
	Pipeline    string
	Repo        string
	Prompt      string
	Vars        map[string]string
	ParentJobID string
	MergeSHA    string
	SourceURL   string
	By          string
	// ActsFor is whom the parent job acts for.
	ActsFor jobs.ActsFor
}

// Trigger creates a linked child job idempotently with Source "trigger" and
// Origin jobstore.OriginTrigger. The bool reports whether this call created it.
func (i *Intake) Trigger(ctx context.Context, request TriggerRequest) (jobstore.Job, bool, error) {
	if request.Key == "" {
		return jobstore.Job{}, false, invalid("key is required")
	}
	if request.Pipeline == "" {
		return jobstore.Job{}, false, invalid("pipeline is required")
	}
	by := strings.TrimSpace(request.By)
	if by == "" {
		by = jobstore.OriginTrigger
	}
	return i.start(ctx, start{
		source:      jobstore.OriginTrigger,
		origin:      jobstore.OriginTrigger,
		link:        request.SourceURL,
		key:         request.Key,
		pipeline:    request.Pipeline,
		repo:        request.Repo,
		prompt:      request.Prompt,
		vars:        request.Vars,
		parentJobID: request.ParentJobID,
		mergeSHA:    request.MergeSHA,
		by:          by,
		actsFor:     request.ActsFor,
	})
}

// start is a job from any source that names its pipeline, repository and prompt.
// origin is where it came from, such as web or linear, and link is the URL
// of the original issue or message, if there is one.
type start struct {
	source, origin, link, key, pipeline, repo, baseBranch, prompt, title, harness, model, by string
	parentJobID, mergeSHA                                                                    string
	vars                                                                                     map[string]string
	runsOn                                                                                   []string
	actsFor                                                                                  jobs.ActsFor
	// preResolved skips re-looking up the pipeline and resolving its vars when
	// the caller (such as Poller) has already validated against Intake.
	preResolved  bool
	resolvedVars map[string]string
}

func (i *Intake) start(ctx context.Context, job start) (jobstore.Job, bool, error) {
	if existing, err := i.Store.JobBySourceKey(ctx, job.key); err == nil {
		return existing, false, nil
	} else if !errors.Is(err, jobstore.ErrNotFound) {
		return jobstore.Job{}, false, err
	}
	var pipeline factory.Pipeline
	if !job.preResolved {
		// A one-off job names no pipeline and gets the default one.
		defaultPipeline, pipelines := i.pipelineConfig()
		if job.pipeline == "" {
			job.pipeline = defaultPipeline
		}
		if pipelines == nil {
			return jobstore.Job{}, false, invalid("pipeline %q does not exist", job.pipeline)
		}
		var ok bool
		pipeline, ok = pipelines(job.pipeline)
		if !ok {
			return jobstore.Job{}, false, invalid("pipeline %q does not exist", job.pipeline)
		}
	}
	repository, connected, err := i.repository(ctx, job.repo)
	if err != nil {
		return jobstore.Job{}, false, err
	}
	if !connected {
		return jobstore.Job{}, false, invalid("repository %q is not connected", job.repo)
	}
	resolvedVars := job.resolvedVars
	if !job.preResolved {
		var inputVars map[string]string
		for name, value := range job.vars {
			if name == repoVar {
				continue
			}
			if inputVars == nil {
				inputVars = make(map[string]string, len(job.vars))
			}
			inputVars[name] = value
		}
		resolvedVars, err = pipeline.ResolveVars(inputVars)
		if err != nil {
			return jobstore.Job{}, false, invalid("%v", err)
		}
	}
	prompt := strings.TrimSpace(job.prompt)
	if prompt == "" {
		return jobstore.Job{}, false, invalid("prompt is required")
	}
	jobTitle := title(job.title)
	if jobTitle == "" {
		jobTitle = title(prompt)
	}
	return i.Orchestrator.Start(ctx, jobstore.NewJob{
		Source:      job.source,
		Origin:      job.origin,
		SourceURL:   job.link,
		Repo:        repository,
		BaseBranch:  job.baseBranch,
		Title:       jobTitle,
		Body:        prompt,
		Agent:       job.pipeline,
		Harness:     job.harness,
		Model:       job.model,
		RunsOn:      job.runsOn,
		Vars:        resolvedVars,
		ParentJobID: job.parentJobID,
		MergeSHA:    job.mergeSHA,
		CreatedBy:   job.by,
		ActsFor:     job.actsFor,
		SourceKey:   job.key,
	})
}

// title is the text's first line, cut to a length a list can show.
func title(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	line = strings.TrimSpace(line)
	if utf8.RuneCountInString(line) <= maxTitleRunes {
		return line
	}
	runes := []rune(line)
	return strings.TrimSpace(string(runes[:maxTitleRunes-1])) + "…"
}
