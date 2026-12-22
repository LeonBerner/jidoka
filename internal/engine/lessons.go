package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/lessons"
	lessonstore "github.com/LeonBerner/jidoka/internal/lessons/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

const readsPerPass = 50

func isLessonsPass(pipeline factory.Pipeline) bool {
	return slices.ContainsFunc(pipeline.Steps, func(step runnerv1.Step) bool { return runnerv1.IsLessonsPlanStep(step.Run) })
}

func lessonsConfig(vars map[string]string) lessons.Config {
	config := lessons.Defaults
	for name, field := range map[string]*int{"threshold": &config.Threshold, "min_merged_jobs": &config.MinMergedJobs} {
		if value, err := strconv.Atoi(vars[name]); err == nil && value > 0 {
			*field = value
		}
	}
	return config
}

// collectLessons keeps each job with its evidence in one transaction, so a
// crash midway costs only the jobs not yet read.
func (e *Engine) collectLessons(ctx context.Context, pipeline factory.Pipeline, pass jobstore.Job) error {
	if e.Lessons == nil || pass.Eval || !isLessonsPass(pipeline) {
		return nil
	}
	if err := e.settleLessons(ctx); err != nil {
		return err
	}
	now := e.now()
	merged, err := e.Store.MergedSince(ctx, now.Add(-lessons.Defaults.Quiet()), jobs.EveryRepo())
	if err != nil {
		return err
	}
	facts := map[string]jobstore.Facts{}
	var reads []lessonstore.Read
	for _, job := range merged {
		pipeline, known := e.currentFactory().Pipeline(job.Pipeline)
		if job.MergedAt == nil || job.PRState != jobs.PRMerged || (known && isLessonsPass(pipeline)) {
			continue
		}
		facts[job.ID] = job
		reads = append(reads, lessonstore.Read{JobID: job.ID, MergedAt: *job.MergedAt})
	}
	unread, err := e.Lessons.Unread(ctx, reads)
	if err != nil {
		return err
	}
	may := e.mayStartMemo(ctx)
	for _, read := range unread[:min(len(unread), readsPerPass)] {
		evidence, err := e.correctionsOf(ctx, facts[read.JobID], may)
		if err != nil {
			return err
		}
		if err := e.Lessons.Keep(ctx, read, evidence); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) settleLessons(ctx context.Context) error {
	proposed, err := e.Lessons.Lessons(ctx, lessons.Proposed)
	if err != nil {
		return err
	}
	for _, lesson := range proposed {
		outcome := lessons.Lost
		job, err := e.Store.Job(ctx, lesson.ProposedIn)
		switch {
		case errors.Is(err, jobstore.ErrNotFound):
		case err != nil:
			return err
		case job.PRState == jobs.PRMerged:
			outcome = lessons.Landed
		case job.PRState == jobs.PRClosed:
			outcome = lessons.Closed
		case job.HasOpenPR() || job.State == jobs.Working || job.State == jobs.Waiting:
			outcome = lessons.Open
		}
		if to := lessons.Settle(lesson, outcome); to != lesson.State {
			if err := e.Lessons.Settle(ctx, lesson.ID, lesson.State, to); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *Engine) correctionsOf(ctx context.Context, facts jobstore.Facts, may func(string) bool) ([]lessons.Evidence, error) {
	job, err := e.Store.Job(ctx, facts.ID)
	switch {
	case errors.Is(err, jobstore.ErrNotFound):
		return nil, nil
	case err != nil || job.PRNumber == 0:
		return nil, err
	}
	host, repo, err := e.forges().Resolve(job.Repo)
	if err != nil {
		return nil, nil
	}
	comments, err := host.ReviewComments(ctx, repo, job.PRNumber)
	if err == nil {
		var commits []forge.Commit
		if commits, err = host.PullCommits(ctx, repo, job.PRNumber); err == nil {
			return e.correctionsFrom(ctx, facts, host.PRURL(repo, job.PRNumber), comments, commits, may)
		}
	}
	if forge.IsNotFound(err) || forge.IsPermanent(err) {
		fmt.Fprintf(e.Log, "jidoka: lessons: job %s's pull request gives no corrections: %v\n", facts.ID, err)
		return nil, nil
	}
	return nil, err
}

func (e *Engine) correctionsFrom(ctx context.Context, facts jobstore.Facts, prURL string, comments []forge.ReviewComment, commits []forge.Commit, may func(string) bool) ([]lessons.Evidence, error) {
	entries, err := e.Store.Entries(ctx, facts.ID)
	if err != nil {
		return nil, err
	}
	found, err := e.Runs.ForJob(ctx, facts.ID)
	if err != nil {
		return nil, err
	}
	job := lessons.JobFacts{JobID: facts.ID, Repo: facts.Repo, PRURL: prURL, MergedAt: *facts.MergedAt, StewardRuns: facts.StewardRetries}
	for _, entry := range entries {
		// A comment on the pull request is among comments already.
		if entry.Kind == jobstore.EntryComment && !jobs.IsPRComment(entry.SourceKey) {
			job.Replies = append(job.Replies, lessons.Note{Author: entry.Author, Body: entry.Body, At: entry.CreatedAt})
		}
	}
	for _, run := range found {
		// A merge gate run judges a change and makes none.
		if run.Head != "" || run.QueuedAt == nil {
			continue
		}
		counted := lessons.Run{QueuedAt: *run.QueuedAt}
		if run.Status == runs.Failed {
			counted.Failed = run.FailedStep
			for _, stage := range run.Stages {
				if stage.Name == run.FailedStep && stage.Error != "" {
					counted.Failed += ": " + stage.Error
				}
			}
		}
		job.Runs = append(job.Runs, counted)
	}
	return lessons.Corrections(job, comments, commits, may), nil
}

// A login that mayStartMemo cannot ask about counts for nothing.
func (e *Engine) mayStartMemo(ctx context.Context) func(string) bool {
	known := map[string]bool{}
	return func(login string) bool {
		if e.MayStartJobs == nil || login == e.Handle {
			return false
		}
		may, ok := known[login]
		if !ok {
			var err error
			if may, err = e.MayStartJobs(ctx, login); err != nil {
				fmt.Fprintf(e.Log, "jidoka: may %s start jobs: %v\n", login, err)
			}
			known[login] = may
		}
		return may
	}
}

func (e *Engine) lessonsInput(ctx context.Context, job jobstore.Job) (lessons.Input, error) {
	config := lessonsConfig(job.Vars)
	since := e.now().Add(-config.Quiet())
	free, held, err := e.Lessons.Input(ctx, since)
	if err != nil {
		return lessons.Input{}, err
	}
	read, err := e.Lessons.ReadSince(ctx, since)
	return lessons.Input{Config: config, MergedJobs: read, Evidence: free, Lessons: held}, err
}

// lessonsFiles puts the pass's input among the prompts, where no step can
// change it.
func (e *Engine) lessonsFiles(ctx context.Context, files map[string]string, part factory.Pipeline, job jobstore.Job) (map[string]string, error) {
	if e.Lessons == nil || !isLessonsPass(part) {
		return files, nil
	}
	input, err := e.lessonsInput(ctx, job)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	files = maps.Clone(files)
	if files == nil {
		files = map[string]string{}
	}
	files[runnerv1.LessonsInputFile] = string(body)
	return files, nil
}

// landLessons records a lessons pass only after its run's completion moved the
// job, and only when the run still succeeded. The completion is saved already,
// so a failure here loses the lessons and is only logged.
func (e *Engine) landLessons(ctx context.Context, fac *factory.Factory, job jobstore.Job, runID, reported string) {
	if reported == "" {
		return
	}
	run, err := e.Runs.Get(ctx, runID)
	if err == nil && run.Status != runs.Succeeded {
		return
	}
	if err == nil {
		err = e.applyLessons(ctx, fac, job, reported)
	}
	if err != nil {
		fmt.Fprintf(e.Log, "jidoka: lessons: job %s run %s: %v\n", job.ID, runID, err)
	}
}

// applyLessons plans the pass again from the store, so the run's word counts
// only for how the evidence groups, never for what qualifies.
func (e *Engine) applyLessons(ctx context.Context, fac *factory.Factory, job jobstore.Job, reported string) error {
	pipeline, ok := fac.Pipeline(job.Agent)
	if e.Lessons == nil || reported == "" || job.Eval || !ok || !isLessonsPass(pipeline) {
		return nil
	}
	var groups []lessons.Group
	if len(reported) > runnerv1.MaxControlFileBytes || json.Unmarshal([]byte(reported), &groups) != nil {
		fmt.Fprintf(e.Log, "jidoka: lessons: job %s reported groups Jidoka cannot read, so they change nothing\n", job.ID)
		return nil
	}
	input, err := e.lessonsInput(ctx, job)
	if err != nil {
		return err
	}
	return e.Lessons.Apply(ctx, lessons.Plan(input, groups, job.ID, e.now()))
}
