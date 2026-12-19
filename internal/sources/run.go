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
	repoVar       = "repo"
)

type RunRequest struct {
	Key        string            `json:"key"`
	Pipeline   string            `json:"pipeline,omitempty"`
	BaseBranch string            `json:"base_branch,omitempty"`
	Vars       map[string]string `json:"vars"`
	Prompt     string            `json:"prompt"`
	// Title is the prompt's first line when empty.
	Title string `json:"title,omitempty"`
	harness.Override
	RunsOn []string `json:"runs_on,omitempty"`
	// Origin is jobstore.OriginWeb for the web app, and jobstore.OriginAPI
	// otherwise. The caller sets it, not the body.
	Origin string `json:"-"`
	// ActsFor is who the job acts for, which the caller sets too.
	ActsFor jobs.ActsFor `json:"-"`
}

// A repeated key returns the first job, so a caller can retry safely. The bool
// reports whether this call created it.
func (i *Intake) Run(ctx context.Context, request RunRequest, by string) (jobstore.Job, bool, error) {
	if request.Key == "" || len(request.Key) > maxRequestIDBytes {
		return jobstore.Job{}, false, invalid("key is required and at most %d bytes", maxRequestIDBytes)
	}
	if err := runnerv1.ValidateBaseBranch(request.BaseBranch); err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
	pipeline := strings.TrimSpace(request.Pipeline)
	override := harness.TrimOverride(request.Override)
	if err := harness.ValidateOverride(override); err != nil {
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
		override:   override,
		runsOn:     runsOn,
		by:         by,
		actsFor:    request.ActsFor,
	})
}

// TriggerRequest starts a child job from a parent job's trigger step or on_merge
// rule. A repeated Key starts no second job.
type TriggerRequest struct {
	Key      string
	Pipeline string
	Repo     string
	// Title is the child's title. Empty takes it from Prompt.
	Title       string
	Prompt      string
	Vars        map[string]string
	ParentJobID string
	MergeSHA    string
	SourceURL   string
	By          string
	// ActsFor is whom the parent job acts for.
	ActsFor jobs.ActsFor
	// Later are the linked jobs the child starts when its pull request opens
	// or merges.
	Later jobstore.Later
}

// The bool reports whether this call created the job.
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
		title:       strings.TrimSpace(request.Title),
		prompt:      request.Prompt,
		vars:        request.Vars,
		parentJobID: request.ParentJobID,
		mergeSHA:    request.MergeSHA,
		by:          by,
		actsFor:     request.ActsFor,
		later:       request.Later,
	})
}

// origin is where the job came from, such as web or linear, and link is the URL
// of the original issue or message, if there is one.
type start struct {
	source, origin, link, key, pipeline, repo, baseBranch, prompt, title, by string
	parentJobID, mergeSHA                                                    string
	override                                                                 harness.Override
	vars                                                                     map[string]string
	runsOn                                                                   []string
	actsFor                                                                  jobs.ActsFor
	later                                                                    jobstore.Later
	// preResolved means the caller, such as Poller, already validated the
	// pipeline and resolved its vars.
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
		if err := pipeline.CheckOverride(job.override); err != nil {
			return jobstore.Job{}, false, invalid("%v", err)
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
		Override:    job.override,
		RunsOn:      job.runsOn,
		Vars:        resolvedVars,
		ParentJobID: job.parentJobID,
		MergeSHA:    job.mergeSHA,
		CreatedBy:   job.by,
		ActsFor:     job.actsFor,
		SourceKey:   job.key,
		Later:       job.later,
	})
}

func title(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	line = strings.TrimSpace(line)
	if utf8.RuneCountInString(line) <= maxTitleRunes {
		return line
	}
	runes := []rune(line)
	return strings.TrimSpace(string(runes[:maxTitleRunes-1])) + "…"
}
