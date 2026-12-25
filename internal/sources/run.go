package sources

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/step/contract"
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
	Title      string            `json:"title,omitempty"`
	contract.AgentOptions
	RunsOn []string `json:"runs_on,omitempty"`
	// The caller sets Origin, not the body.
	Origin string `json:"-"`
	// The caller sets ActsFor too.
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
	options := contract.TrimAgentOptions(request.AgentOptions)
	if err := contract.ValidateAgentOptions(options); err != nil {
		return jobstore.Job{}, false, invalid("%v", err)
	}
	runsOn, err := runnerv1.NormalizeLabels(request.RunsOn)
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
		options:    options,
		runsOn:     runsOn,
		by:         by,
		actsFor:    request.ActsFor,
	})
}

// A repeated SourceKey starts no second job.
func (i *Intake) Trigger(ctx context.Context, trigger jobstore.Trigger) (jobstore.Job, bool, error) {
	if trigger.SourceKey == "" {
		return jobstore.Job{}, false, invalid("key is required")
	}
	if trigger.Pipeline == "" {
		return jobstore.Job{}, false, invalid("pipeline is required")
	}
	by := strings.TrimSpace(trigger.CreatedBy)
	if by == "" {
		by = jobstore.OriginTrigger
	}
	return i.start(ctx, start{
		source:      jobstore.OriginTrigger,
		origin:      jobstore.OriginTrigger,
		link:        trigger.SourceURL,
		key:         trigger.SourceKey,
		pipeline:    trigger.Pipeline,
		repo:        trigger.Repo,
		title:       strings.TrimSpace(trigger.Title),
		prompt:      trigger.Prompt,
		vars:        trigger.Vars,
		parentJobID: trigger.ParentJobID,
		mergeSHA:    trigger.MergeSHA,
		by:          by,
		actsFor:     trigger.ActsFor,
		later:       trigger.Later,
	})
}

type start struct {
	source, origin, link, key, pipeline, repo, baseBranch, prompt, title, by string
	parentJobID, mergeSHA                                                    string
	options                                                                  contract.AgentOptions
	vars                                                                     map[string]string
	runsOn                                                                   []string
	actsFor                                                                  jobs.ActsFor
	later                                                                    jobstore.Later
	forkOf, baseSHA                                                          string
	budget                                                                   *jobs.Budget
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
		now := i.Live.Settings()
		if job.pipeline == "" {
			job.pipeline = now.DefaultPipeline
		}
		var ok bool
		pipeline, ok = now.Pipeline(job.pipeline)
		if !ok {
			return jobstore.Job{}, false, invalid("pipeline %q does not exist", job.pipeline)
		}
		if err := pipeline.CheckAgentOptions(job.options); err != nil {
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
		Source:       job.source,
		Origin:       job.origin,
		SourceURL:    job.link,
		Repo:         repository,
		BaseBranch:   job.baseBranch,
		Title:        jobTitle,
		Body:         prompt,
		Agent:        job.pipeline,
		AgentOptions: job.options,
		RunsOn:       job.runsOn,
		Vars:         resolvedVars,
		ParentJobID:  job.parentJobID,
		MergeSHA:     job.mergeSHA,
		CreatedBy:    job.by,
		ActsFor:      job.actsFor,
		SourceKey:    job.key,
		Later:        job.later,
		ForkOf:       job.forkOf,
		BaseSHA:      job.baseSHA,
		Budget:       job.budget,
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
