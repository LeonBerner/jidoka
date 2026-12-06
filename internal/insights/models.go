package insights

import (
	"sort"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

type modelKey struct {
	step    string
	harness string
	model   string
}

// jobOutcome is how far a job got and how much help it needed, which every
// model that worked on it shares.
type jobOutcome struct {
	opened   bool
	merged   bool
	touches  int
	reworked bool
}

type modelAccum struct {
	key         modelKey
	runs        map[string]struct{}
	jobs        map[string]struct{}
	steps       int
	passed      int
	failed      int
	cancelled   int
	durations   []int64
	costs       []float64
	tokens      int64
	cost        float64
	hasCost     bool
	costUnknown int
}

func newModelAccum(key modelKey) *modelAccum {
	return &modelAccum{key: key, runs: map[string]struct{}{}, jobs: map[string]struct{}{}}
}

// record adds one stage that ran the model. Its tokens and cost are the
// model's share of them.
func (acc *modelAccum) record(runID, jobID string, stage runstore.AgentStage, tokenShare int64, costShare float64) {
	acc.runs[runID] = struct{}{}
	acc.jobs[jobID] = struct{}{}
	acc.steps++
	switch stage.State {
	case runs.Succeeded:
		acc.passed++
	case runs.Cancelled:
		acc.cancelled++
	case runs.Waiting:
		// Gate pause stage is not a failure.
	default:
		acc.failed++
	}
	if stage.DurationMillis > 0 {
		acc.durations = append(acc.durations, stage.DurationMillis)
	}
	if stage.Tokens != nil {
		acc.tokens += tokenShare
	}
	if stage.Cost != nil {
		acc.cost += costShare
		acc.hasCost = true
		acc.costs = append(acc.costs, costShare)
	}
	if stage.CostUnknown {
		acc.costUnknown++
	}
}

// outcomeOf is how far job got. Its touches are the reviews people left and the
// replies and reruns up to the merge.
func (b *builder) outcomeOf(job jobstore.Facts) jobOutcome {
	replyReruns := 0
	for _, touch := range b.touches[job.ID] {
		if (touch.Kind == jobs.TouchReply || touch.Kind == jobs.TouchRerun) && (job.MergedAt == nil || !touch.At.After(*job.MergedAt)) {
			replyReruns++
		}
	}
	return jobOutcome{
		opened:   job.PROpenedAt != nil || job.MergedAt != nil,
		merged:   job.MergedAt != nil,
		touches:  job.HumanReviews + replyReruns,
		reworked: replyReruns > 0,
	}
}

// uniqueModels lists the distinct (harness, model) pairs a stage ran, in order.
func uniqueModels(agents []runnerv1.Agent) []modelKey {
	seen := map[modelKey]struct{}{}
	unique := make([]modelKey, 0, len(agents))
	for _, a := range agents {
		if a.Harness == "" {
			continue
		}
		k := modelKey{harness: a.Harness, model: a.Model}
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		unique = append(unique, k)
	}
	return unique
}

// countModels aggregates agent stage performance by (harness, model) and by
// (step, harness, model). When a single stage ran multiple distinct
// (harness, model) pairs, its tokens and cost are split evenly across them so
// totals across models are never double-counted.
func (b *builder) countModels() {
	overall := map[modelKey]*modelAccum{}
	byStep := map[modelKey]*modelAccum{}
	outcomes := map[string]jobOutcome{}

	get := func(m map[modelKey]*modelAccum, key modelKey) *modelAccum {
		acc := m[key]
		if acc == nil {
			acc = newModelAccum(key)
			m[key] = acc
		}
		return acc
	}

	b.eachRun(func(run runstore.EndedRun, job jobstore.Facts) {
		for _, stage := range run.AgentStages {
			unique := uniqueModels(stage.Agents)
			if len(unique) == 0 {
				continue
			}
			if _, ok := outcomes[job.ID]; !ok {
				outcomes[job.ID] = b.outcomeOf(job)
			}

			share := len(unique)
			var tokenShare int64
			if stage.Tokens != nil {
				tokenShare = *stage.Tokens / int64(share)
			}
			var costShare float64
			if stage.Cost != nil {
				costShare = *stage.Cost / float64(share)
			}
			for _, pair := range unique {
				get(overall, pair).record(run.ID, job.ID, stage, tokenShare, costShare)
				get(byStep, modelKey{step: stage.Name, harness: pair.harness, model: pair.model}).record(run.ID, job.ID, stage, tokenShare, costShare)
			}
		}
	})

	finalize := func(acc *modelAccum) ModelStats {
		ms := ModelStats{
			Step:           acc.key.step,
			Harness:        acc.key.harness,
			Model:          acc.key.model,
			Runs:           len(acc.runs),
			Steps:          acc.steps,
			Passed:         acc.passed,
			Failed:         acc.failed,
			Cancelled:      acc.cancelled,
			DurationMillis: spread(acc.durations),
			Tokens:         acc.tokens,
			Cost:           acc.cost,
			HasCost:        acc.hasCost,
			MedianCost:     medianFloat(acc.costs),
			CostUnknown:    acc.costUnknown,
		}
		if finished := acc.passed + acc.failed; finished > 0 {
			rate := float64(acc.passed) / float64(finished)
			ms.PassRate = &rate
		}
		var opened, merged, totalTouches, reworked int
		for jobID := range acc.jobs {
			out := outcomes[jobID]
			if out.opened {
				opened++
			}
			if out.merged {
				merged++
				totalTouches += out.touches
			}
			if out.reworked {
				reworked++
			}
		}
		ms.OpenedPRs = opened
		ms.MergedPRs = merged
		if opened > 0 {
			rate := float64(merged) / float64(opened)
			ms.MergeRate = &rate
		}
		if merged > 0 {
			perPR := float64(totalTouches) / float64(merged)
			ms.TouchesPerPR = &perPR
		}
		if len(acc.jobs) > 0 {
			rate := float64(reworked) / float64(len(acc.jobs))
			ms.ReworkRate = &rate
		}
		return ms
	}

	stats := &b.stats
	stats.Models = make([]ModelStats, 0, len(overall))
	for _, acc := range overall {
		stats.Models = append(stats.Models, finalize(acc))
	}
	sort.Slice(stats.Models, func(a, c int) bool {
		if stats.Models[a].Steps != stats.Models[c].Steps {
			return stats.Models[a].Steps > stats.Models[c].Steps
		}
		if stats.Models[a].Runs != stats.Models[c].Runs {
			return stats.Models[a].Runs > stats.Models[c].Runs
		}
		if stats.Models[a].Harness != stats.Models[c].Harness {
			return stats.Models[a].Harness < stats.Models[c].Harness
		}
		return stats.Models[a].Model < stats.Models[c].Model
	})

	stats.ModelSteps = make([]ModelStats, 0, len(byStep))
	for _, acc := range byStep {
		stats.ModelSteps = append(stats.ModelSteps, finalize(acc))
	}
	sort.Slice(stats.ModelSteps, func(a, c int) bool {
		oa, oc := stepOrder(stats.ModelSteps[a].Step), stepOrder(stats.ModelSteps[c].Step)
		if oa != oc {
			return oa < oc
		}
		if stats.ModelSteps[a].Step != stats.ModelSteps[c].Step {
			return stats.ModelSteps[a].Step < stats.ModelSteps[c].Step
		}
		if stats.ModelSteps[a].Steps != stats.ModelSteps[c].Steps {
			return stats.ModelSteps[a].Steps > stats.ModelSteps[c].Steps
		}
		if stats.ModelSteps[a].Harness != stats.ModelSteps[c].Harness {
			return stats.ModelSteps[a].Harness < stats.ModelSteps[c].Harness
		}
		return stats.ModelSteps[a].Model < stats.ModelSteps[c].Model
	})
}

func stepOrder(name string) int {
	switch name {
	case "implement":
		return 0
	case "review":
		return 1
	case "revise":
		return 2
	case "publish":
		return 3
	default:
		return 4
	}
}
