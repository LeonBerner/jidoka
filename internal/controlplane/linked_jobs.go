package controlplane

import (
	"context"
	"maps"
	"sync"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
)

const checksReadTimeout = 3 * time.Second

func (v jobViews) pullRequestMessage(record record.Job, members map[string]string) *tsunev1.PullRequest {
	if record.PRNumber <= 0 {
		return nil
	}
	return &tsunev1.PullRequest{
		Number:         int32(record.PRNumber),
		State:          pullRequestStates.value(record.PRState, tsunev1.PullRequestState_PULL_REQUEST_STATE_UNSPECIFIED),
		StateChangedAt: timestampPointer(record.PRStateAt),
		Url:            v.current.Settings().Forges.PRURL(record.Repo, record.PRNumber),
		WaitsForChecks: engine.WaitsForChecks(record),
		MergedBy:       mergedBy(record.Job, members),
	}
}

func (v jobViews) readChecks(ctx context.Context, records []record.Job, set func(index int, checks *tsunev1.ChecksSummary)) {
	forges := v.current.Settings().Forges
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
			set(index, checksSummary(checks))
		})
	}
	wg.Wait()
}

func checksSummary(checks []forge.Check) *tsunev1.ChecksSummary {
	summary := &tsunev1.ChecksSummary{}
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

func gateTriggers(shown []engine.GateTrigger) []*tsunev1.GateTrigger {
	var triggers []*tsunev1.GateTrigger
	for _, trigger := range shown {
		triggers = append(triggers, &tsunev1.GateTrigger{Step: trigger.Step, From: trigger.From, Jobs: plannedJobs(trigger.Jobs), Missing: trigger.Missing, Invalid: trigger.Invalid})
	}
	return triggers
}

func plannedJobs(entries []runnerv1.LinkedJob) []*tsunev1.PlannedJob {
	planned := make([]*tsunev1.PlannedJob, 0, len(entries))
	for _, entry := range entries {
		planned = append(planned, &tsunev1.PlannedJob{
			Repo: entry.Repo, Title: entry.Title, Prompt: entry.Prompt, Pipeline: entry.Pipeline, Vars: maps.Clone(entry.Vars),
			OnPr: plannedJobs(entry.OnPR), OnMerge: plannedJobs(entry.OnMerge),
		})
	}
	return planned
}
