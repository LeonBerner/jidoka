package controlplane

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// maxLinkedJobs bounds the linked jobs one job's page lists.
const maxLinkedJobs = 200

// checksReadTimeout bounds asking the forge how the linked jobs' pull requests'
// checks stand, so a slow forge leaves them out and the page still loads.
const checksReadTimeout = 3 * time.Second

// linkedJobs are the jobs parentID started and the jobs they started in turn,
// each after the job that started it. It leaves out those the caller may not
// read, and the jobs those started.
func (s *Server) linkedJobs(ctx context.Context, parentID string) ([]jobstore.Job, error) {
	var found []jobstore.Job
	parents := []string{parentID}
	for len(parents) > 0 && len(found) < maxLinkedJobs {
		var level []jobstore.Job
		for _, parent := range parents {
			children, err := s.store.ChildJobs(ctx, parent)
			if err != nil {
				return nil, err
			}
			level = append(level, children...)
		}
		repos := make([]string, 0, len(level))
		for _, child := range level {
			if !slices.Contains(repos, child.Repo) {
				repos = append(repos, child.Repo)
			}
		}
		readable, err := s.readable(ctx, repos)
		if err != nil {
			return nil, err
		}
		parents = parents[:0]
		for _, child := range level {
			if readable.Has(child.Repo) && len(found) < maxLinkedJobs {
				found = append(found, child)
				parents = append(parents, child.ID)
			}
		}
	}
	// Each child after the job that started it, in the order they started.
	ordered := make([]jobstore.Job, 0, len(found))
	var add func(parent string)
	add = func(parent string) {
		for _, child := range found {
			if child.ParentJobID == parent {
				ordered = append(ordered, child)
				add(child.ID)
			}
		}
	}
	add(parentID)
	return ordered, nil
}

// pullRequestMessage is the job's pull request, or nil before it has one.
func (s *Server) pullRequestMessage(record jobstore.Job, members map[string]string) *jidokav1.PullRequest {
	if record.PRNumber <= 0 {
		return nil
	}
	return &jidokav1.PullRequest{
		Number:         int32(record.PRNumber),
		State:          pullRequestStates.value(record.PRState, jidokav1.PullRequestState_PULL_REQUEST_STATE_UNSPECIFIED),
		StateChangedAt: timestampPointer(record.PRStateAt),
		Url:            s.state().forges.PRURL(record.Repo, record.PRNumber),
		WaitsForChecks: isWaitingForCI(record),
		MergedBy:       mergedBy(record.Job, members),
	}
}

// laterJobs are the entries the child's plan listed under it that have not
// started, each with why it never will once that is certain. startedKeys are
// the request keys of the jobs the child started.
func (s *Server) laterJobs(ctx context.Context, child jobstore.Job, startedKeys map[string]bool) ([]*jidokav1.LaterJob, error) {
	if child.Later.IsZero() {
		return nil, nil
	}
	owes, err := s.store.OwesTriggers(ctx, child.ID)
	if err != nil {
		return nil, err
	}
	var later []*jidokav1.LaterJob
	for _, when := range []string{"on_pr", "on_merge"} {
		entries := child.Later.OnPR
		if when == "on_merge" {
			entries = child.Later.OnMerge
		}
		for index, entry := range entries {
			if startedKeys[fmt.Sprintf("%s:%s:later:%d", when, child.ID, index)] {
				continue
			}
			later = append(later, &jidokav1.LaterJob{Repo: entry.Repo, Title: entry.Title, When: when, WillNotStart: willNotStart(child, when, owes)})
		}
	}
	return later, nil
}

// willNotStart says why a job of the child will never start, or is empty while
// it may. The child starts that job when its pull request opens (on_pr) or
// merges (on_merge).
// owes says one of the child's linked jobs is still to start.
func willNotStart(child jobstore.Job, when string, owes bool) string {
	opened := child.PRNumber > 0
	ended := child.State == jobs.Done || child.State == jobs.Failed || child.State == jobs.Cancelled
	switch {
	case owes:
		return ""
	case when == "on_pr" && opened:
		return "Jidoka did not start it when the pull request opened: its repository or pipeline is no longer allowed"
	case when == "on_merge" && child.MergedAt != nil:
		return "Jidoka did not start it when the pull request merged: its repository or pipeline is no longer allowed"
	case when == "on_merge" && child.State == jobs.Cancelled:
		return "The job before it was cancelled"
	case when == "on_merge" && child.PRState == jobs.PRClosed:
		return "The pull request before it closed without merging"
	case ended && !opened:
		return "The job before it ended without a pull request"
	}
	return ""
}

// addChecks says how the checks of each open pull request stand, as the forge
// tells within checksReadTimeout. One the forge does not answer for is left
// without.
func (s *Server) addChecks(ctx context.Context, records []jobstore.Job, views []*jidokav1.ChildJob) {
	forges := s.state().forges
	if forges == nil {
		return
	}
	ctx, done := context.WithTimeout(ctx, checksReadTimeout)
	defer done()
	var wg sync.WaitGroup
	for index, record := range records {
		if record.PRNumber <= 0 || record.PRState != jobs.PROpen || record.MergedAt != nil {
			continue
		}
		wg.Go(func() {
			host, repo, err := forges.Resolve(record.Repo)
			if err != nil {
				return
			}
			checks, err := host.Checks(ctx, repo, record.PRNumber)
			if err != nil {
				return
			}
			views[index].Checks = checksSummary(checks)
		})
	}
	wg.Wait()
}

func checksSummary(checks []forge.Check) *jidokav1.ChecksSummary {
	summary := &jidokav1.ChecksSummary{}
	for _, check := range checks {
		switch check.State {
		case forge.CheckPass, forge.CheckSkipped:
			summary.Passed++
		case forge.CheckFail, forge.CheckCancelled:
			summary.Failed++
		default:
			summary.Pending++
		}
	}
	return summary
}

// gateTriggers are the jobs the trigger steps after the gate the job waits at
// would start, as the gate's checkpoint holds them.
func (s *Server) gateTriggers(ctx context.Context, record jobstore.Job) ([]*jidokav1.GateTrigger, error) {
	if record.State != jobs.Waiting {
		return nil, nil
	}
	loaded := s.state().factory
	if loaded == nil {
		return nil, nil
	}
	pipeline, ok := loaded.Pipeline(record.Agent)
	if !ok {
		return nil, nil
	}
	paused, found, err := s.runs.LatestCheckpoint(ctx, record.ID)
	if err != nil || !found {
		return nil, err
	}
	var triggers []*jidokav1.GateTrigger
	for _, shown := range engine.GateTriggers(pipeline.WithOverride(record.Override), paused.Checkpoint) {
		triggers = append(triggers, &jidokav1.GateTrigger{Step: shown.Step, From: shown.From, Jobs: plannedJobs(shown.Jobs), Missing: shown.Missing, Invalid: shown.Invalid})
	}
	return triggers, nil
}

func plannedJobs(entries []runnerv1.LinkedJob) []*jidokav1.PlannedJob {
	planned := make([]*jidokav1.PlannedJob, 0, len(entries))
	for _, entry := range entries {
		planned = append(planned, &jidokav1.PlannedJob{
			Repo: entry.Repo, Title: entry.Title, Prompt: entry.Prompt, Pipeline: entry.Pipeline, Vars: maps.Clone(entry.Vars),
			OnPr: plannedJobs(entry.OnPR), OnMerge: plannedJobs(entry.OnMerge),
		})
	}
	return planned
}
