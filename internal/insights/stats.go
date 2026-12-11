package insights

import (
	"context"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// JobCounts counts jobs by where they are now.
type JobCounts struct {
	Total     int `json:"total"`
	Active    int `json:"active"`
	Waiting   int `json:"waiting"`
	Done      int `json:"done"`
	Failed    int `json:"failed"`
	Cancelled int `json:"cancelled"`
}

// RunCounts counts the runs that ended. Timed-out and lost runs are failed.
type RunCounts struct {
	Total     int `json:"total"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
	Cancelled int `json:"cancelled"`
}

// Spread is the median and 90th percentile of a duration, in milliseconds.
// Both are nil when nothing was measured.
type Spread struct {
	Median *int64 `json:"median"`
	P90    *int64 `json:"p90"`
}

// StatsDay is one UTC day: the jobs created, the runs that ended, the pull
// requests opened and merged, spend, human touches, and how many times each
// step ran.
type StatsDay struct {
	Day       string `json:"day"`
	Jobs      int    `json:"jobs"`
	Succeeded int    `json:"succeeded"`
	Failed    int    `json:"failed"`
	Cancelled int    `json:"cancelled"`
	Opened    int    `json:"opened"`
	Merged    int    `json:"merged"`
	// Cost is reported USD spend for runs that ended this day.
	Cost float64 `json:"cost"`
	// HasCost is true when at least one run that ended this day reported a cost.
	HasCost bool `json:"has_cost"`
	// Tokens is the token total for runs that ended this day.
	Tokens int64 `json:"tokens"`
	// CostUnknown is how many runs that ended this day had at least one stage
	// whose harness reports no cost.
	CostUnknown int `json:"cost_unknown"`
	// Context is what Jidoka put into the agents' context in the runs that
	// ended this day.
	Context Context `json:"context"`
	// Touches is the total human touches (replies, reruns and reviews) on pull
	// requests that merged this day.
	Touches int `json:"touches"`
	// Steps counts the steps of the runs that ended this day, by step name.
	// A step that was skipped did not run.
	Steps map[string]int `json:"steps"`
}

// Context is an estimate, at four bytes a token, of what Jidoka put into its
// agents' context: their instructions, the router skill, and the repository's
// CLAUDE.md and AGENTS.md. Tokens adds up the runs that measured it, and Runs
// counts them, so Tokens over Runs is the context a run starts with.
type Context struct {
	Tokens int64 `json:"tokens"`
	Runs   int   `json:"runs"`
}

func (c *Context) add(run runstore.EndedRun) {
	if run.ContextTokens > 0 {
		c.Tokens += run.ContextTokens
		c.Runs++
	}
}

// PRCounts counts the pull requests opened and merged in the range.
type PRCounts struct {
	Opened int `json:"opened"`
	Merged int `json:"merged"`
	// MergeRate is the share of the pull requests opened in the range that
	// have merged, from 0 to 1. It is nil when none was opened.
	MergeRate *float64 `json:"merge_rate"`
}

// StatsMergeGate summarises merge-gate verdicts for jobs created in the
// selected range, optionally filtered to one repository.
type StatsMergeGate struct {
	Evaluated    int `json:"evaluated"`
	Approved     int `json:"approved"`
	AutoMerged   int `json:"auto_merged"`
	HeldPolicy   int `json:"held_policy"`
	HeldTripwire int `json:"held_tripwire"`
	LowRisk      int `json:"low_risk"`
	MediumRisk   int `json:"medium_risk"`
	HighRisk     int `json:"high_risk"`
}

// Cycle is how long the jobs whose pull request merged in the range took,
// from the job starting to its pull request merging, and where the time went.
// A job that merged without a review from a person has no review times.
type Cycle struct {
	Merged   int `json:"merged"`
	Reviewed int `json:"reviewed"`
	// ToMerge is started to merged, ToPR started to pull request opened,
	// ToReview pull request opened to its first review from a person, and
	// ReviewToMerge that review to merged.
	ToMerge       Spread `json:"to_merge"`
	ToPR          Spread `json:"to_pr"`
	ToReview      Spread `json:"to_review"`
	ReviewToMerge Spread `json:"review_to_merge"`
}

// Touches counts the times a person stepped in on the jobs whose pull request
// merged in the range, up to the merge: replies that ran the job again,
// reruns, and reviews from people. Fewer is better.
type Touches struct {
	Replies int `json:"replies"`
	Reruns  int `json:"reruns"`
	Reviews int `json:"reviews"`
	// PerPR is all touches over the merged pull requests. It is nil when none
	// merged.
	PerPR *float64 `json:"per_pr"`
}

// StewardStats summarises automatic PR Steward fixes and rescued pull requests
// in the selected range.
type StewardStats struct {
	Retries int `json:"retries"`
	Rescued int `json:"rescued"`
}

// StatsGroup is the jobs and spend for one pipeline, repository or source.
type StatsGroup struct {
	Name      string `json:"name"`
	JobCounts `json:"jobs"`
	// RunMillis is the median length of this group's runs that ended.
	RunMillis   *int64  `json:"run_millis"`
	Runs        int     `json:"runs"`
	Tokens      int64   `json:"tokens"`
	Cost        float64 `json:"cost"`
	HasCost     bool    `json:"has_cost"`
	CostUnknown int     `json:"cost_unknown"`
	MergedPRs   int     `json:"merged_prs"`
}

// MonthSpend summarises calendar UTC month-to-date spend, tokens and unknown
// cost runs.
type MonthSpend struct {
	// Month is the UTC calendar month, YYYY-MM.
	Month           string   `json:"month"`
	Cost            float64  `json:"cost"`
	HasCost         bool     `json:"has_cost"`
	Tokens          int64    `json:"tokens"`
	Runs            int      `json:"runs"`
	CostUnknown     int      `json:"cost_unknown"`
	MergedPRs       int      `json:"merged_prs"`
	CostPerMergedPR *float64 `json:"cost_per_merged_pr"`
}

// ModelStats summarises one harness and model across the selected range.
// When Step is non-empty, the figures cover that step only.
type ModelStats struct {
	Step           string   `json:"step,omitempty"`
	Harness        string   `json:"harness"`
	Model          string   `json:"model"`
	Runs           int      `json:"runs"`
	Steps          int      `json:"steps"`
	Passed         int      `json:"passed"`
	Failed         int      `json:"failed"`
	Cancelled      int      `json:"cancelled"`
	PassRate       *float64 `json:"pass_rate"`
	OpenedPRs      int      `json:"opened_prs"`
	MergedPRs      int      `json:"merged_prs"`
	MergeRate      *float64 `json:"merge_rate"`
	DurationMillis Spread   `json:"duration_millis"`
	Tokens         int64    `json:"tokens"`
	Cost           float64  `json:"cost"`
	HasCost        bool     `json:"has_cost"`
	MedianCost     *float64 `json:"median_cost"`
	CostUnknown    int      `json:"cost_unknown"`
	TouchesPerPR   *float64 `json:"touches_per_pr"`
	ReworkRate     *float64 `json:"rework_rate"`
}

// Stats is what the dashboard shows for the last Days days, optionally filtered
// to one repository.
type Stats struct {
	Days int `json:"days"`
	// Repo is the repository filter when set.
	Repo string `json:"repo,omitempty"`
	// Repositories lists every repository seen in jobs, unfiltered by Repo,
	// so the dashboard filter can switch between them.
	Repositories []string  `json:"repositories"`
	Jobs         JobCounts `json:"jobs"`
	Runs         RunCounts `json:"runs"`
	// SuccessRate is succeeded over succeeded plus failed runs, from 0 to 1.
	// Cancelled runs do not count. It is nil when no run finished.
	SuccessRate     *float64     `json:"success_rate"`
	RunMillis       Spread       `json:"run_millis"`
	WaitMillis      Spread       `json:"wait_millis"`
	Tokens          int64        `json:"tokens"`
	Cost            float64      `json:"cost"`
	HasCost         bool         `json:"has_cost"`
	CostUnknown     int          `json:"cost_unknown"`
	CostPerMergedPR *float64     `json:"cost_per_merged_pr"`
	Context         Context      `json:"context"`
	MonthSpend      MonthSpend   `json:"month_spend"`
	Daily           []StatsDay   `json:"daily"`
	Pipelines       []StatsGroup `json:"pipelines"`
	Repos           []StatsGroup `json:"repos"`
	// Sources groups the jobs by where they came from, such as web or linear.
	Sources    []StatsGroup   `json:"sources"`
	Models     []ModelStats   `json:"models"`
	ModelSteps []ModelStats   `json:"model_steps"`
	PRs        PRCounts       `json:"prs"`
	MergeGate  StatsMergeGate `json:"merge_gate"`
	Cycle      Cycle          `json:"cycle"`
	Touches    Touches        `json:"touches"`
	Steward    StewardStats   `json:"steward"`
	// Steps names every step that ran in the range, the most run first.
	Steps []string `json:"steps"`
}

func countJob(counts *JobCounts, state jobs.State) {
	counts.Total++
	switch state {
	case jobs.Working:
		counts.Active++
	case jobs.Waiting:
		counts.Waiting++
	case jobs.PRReady, jobs.Done:
		counts.Done++
	case jobs.Cancelled:
		counts.Cancelled++
	default:
		counts.Failed++
	}
}

// Stats summarises the jobs created and runs ended in the last days days,
// today included. A non-empty repo restricts every figure (except Repositories)
// to that repository.
func (in *Insights) Stats(ctx context.Context, days int, repo string) (Stats, error) {
	now := in.now().UTC()
	b := newBuilder(now, days, repo)
	repositories, err := in.jobs.Repos(ctx)
	if err != nil {
		return Stats{}, err
	}
	b.stats.Repositories = append(b.stats.Repositories, repositories...)

	// The month so far may start before the days the dashboard shows, or after.
	since := b.first
	if b.monthStart.Before(since) {
		since = b.monthStart
	}
	if b.moved, err = in.jobs.MovedSince(ctx, since, repo); err != nil {
		return Stats{}, err
	}
	if b.ended, err = in.runs.Ended(ctx, since); err != nil {
		return Stats{}, err
	}
	if b.owners, err = in.ownersOf(ctx, b.ended, repo); err != nil {
		return Stats{}, err
	}
	if b.touches, err = in.touchesOf(ctx, b.touchedJobs()); err != nil {
		return Stats{}, err
	}

	b.countJobs()
	b.countRuns()
	b.countPullRequests()
	b.countMergeGate()
	if b.stats.PRs.Merged > 0 && b.stats.HasCost {
		perPR := b.stats.Cost / float64(b.stats.PRs.Merged)
		b.stats.CostPerMergedPR = &perPR
	}
	b.stats.Pipelines = groups(b.pipelines, b.pipelineLengths)
	b.stats.Repos = groups(b.repos, b.repoLengths)
	b.stats.Sources = groups(b.sources, b.sourceLengths)
	b.countMonth()
	b.countSteward()
	b.countSteps()
	b.countModels()
	return b.stats, nil
}

// ownersOf returns the facts of the job of each ended run, by job ID. A job
// that is not in repo, or no longer exists, is left out, and so are its runs.
func (in *Insights) ownersOf(ctx context.Context, ended []runstore.EndedRun, repo string) (map[string]jobstore.Facts, error) {
	seen := map[string]bool{}
	ids := []string{}
	for _, run := range ended {
		if !seen[run.JobID] {
			seen[run.JobID] = true
			ids = append(ids, run.JobID)
		}
	}
	facts, err := in.jobs.FactsOf(ctx, ids, repo)
	if err != nil {
		return nil, err
	}
	owners := make(map[string]jobstore.Facts, len(facts))
	for _, job := range facts {
		owners[job.ID] = job
	}
	return owners, nil
}

// touchesOf returns the times people stepped in on each of ids, by job ID.
func (in *Insights) touchesOf(ctx context.Context, ids []string) (map[string][]jobstore.HumanTouch, error) {
	touches, err := in.jobs.TouchesOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	byJob := map[string][]jobstore.HumanTouch{}
	for _, touch := range touches {
		byJob[touch.JobID] = append(byJob[touch.JobID], touch)
	}
	return byJob, nil
}

// builder fills a Stats from the facts the stores returned for it.
type builder struct {
	stats Stats
	// first is the start of the first day shown, and monthStart the start of the
	// UTC month that contains the last.
	first, monthStart time.Time
	// index is the position of each shown day in stats.Daily.
	index map[string]int

	// moved are the jobs created, changed, opened or merged since the earlier of
	// first and monthStart, and ended the runs that ended since. owners holds the
	// job of each ended run that is in the repo, and touches the people's touches
	// on the jobs that need them.
	moved   []jobstore.Facts
	ended   []runstore.EndedRun
	owners  map[string]jobstore.Facts
	touches map[string][]jobstore.HumanTouch

	pipelines, repos, sources                   map[string]*StatsGroup
	pipelineLengths, repoLengths, sourceLengths map[string][]int64
}

func newBuilder(now time.Time, days int, repo string) *builder {
	today := now.Truncate(24 * time.Hour)
	first := today.AddDate(0, 0, 1-days)
	b := &builder{
		stats: Stats{
			Days:         days,
			Repo:         repo,
			Repositories: []string{},
			Daily:        make([]StatsDay, 0, days),
			Models:       []ModelStats{},
			ModelSteps:   []ModelStats{},
		},
		first:           first,
		monthStart:      time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC),
		index:           map[string]int{},
		pipelines:       map[string]*StatsGroup{},
		repos:           map[string]*StatsGroup{},
		sources:         map[string]*StatsGroup{},
		pipelineLengths: map[string][]int64{},
		repoLengths:     map[string][]int64{},
		sourceLengths:   map[string][]int64{},
	}
	for day := first; !day.After(today); day = day.AddDate(0, 0, 1) {
		b.index[day.Format(time.DateOnly)] = len(b.stats.Daily)
		b.stats.Daily = append(b.stats.Daily, StatsDay{Day: day.Format(time.DateOnly), Steps: map[string]int{}})
	}
	return b
}

// touchedJobs lists the jobs whose touches the stats count: those whose pull
// request merged in the range, and those of the runs that ended.
func (b *builder) touchedJobs() []string {
	ids := map[string]bool{}
	for _, job := range b.moved {
		if job.MergedAt != nil && !job.MergedAt.Before(b.first) {
			ids[job.ID] = true
		}
	}
	for id := range b.owners {
		ids[id] = true
	}
	return slices.Sorted(maps.Keys(ids))
}

func (b *builder) group(groups map[string]*StatsGroup, name string) *StatsGroup {
	if groups[name] == nil {
		groups[name] = &StatsGroup{Name: name}
	}
	return groups[name]
}

// day is the position in stats.Daily of the day at falls on, if it is shown.
func (b *builder) day(at time.Time) (int, bool) {
	i, ok := b.index[at.Format(time.DateOnly)]
	return i, ok
}

// inRange reports whether at falls in the days shown.
func (b *builder) inRange(at *time.Time) bool { return at != nil && !at.Before(b.first) }

// eachRun calls visit for each run that ended in the range, with its job. A
// run whose job is not in the repo is skipped.
func (b *builder) eachRun(visit func(runstore.EndedRun, jobstore.Facts)) {
	for _, run := range b.ended {
		if job, ok := b.owners[run.JobID]; ok && !run.EndedAt.Before(b.first) {
			visit(run, job)
		}
	}
}

// countJobs counts the jobs created in the range, by where they are now.
func (b *builder) countJobs() {
	for _, job := range b.moved {
		if job.CreatedAt.Before(b.first) {
			continue
		}
		countJob(&b.stats.Jobs, job.State)
		countJob(&b.group(b.pipelines, job.Pipeline).JobCounts, job.State)
		countJob(&b.group(b.repos, job.Repo).JobCounts, job.State)
		countJob(&b.group(b.sources, job.Origin).JobCounts, job.State)
		if i, ok := b.day(job.CreatedAt); ok {
			b.stats.Daily[i].Jobs++
		}
	}
}

// countRuns counts the runs that ended in the range: how they ended, what they
// used, and how long they waited and ran.
func (b *builder) countRuns() {
	stats := &b.stats
	var lengths, waits []int64
	b.eachRun(func(run runstore.EndedRun, job jobstore.Facts) {
		stats.Tokens += run.Tokens
		if run.Cost != nil {
			stats.Cost += *run.Cost
			stats.HasCost = true
		}
		if run.CostUnknown {
			stats.CostUnknown++
		}
		stats.Context.add(run)
		stats.Runs.Total++

		for _, g := range []*StatsGroup{b.group(b.pipelines, job.Pipeline), b.group(b.repos, job.Repo), b.group(b.sources, job.Origin)} {
			g.Runs++
			g.Tokens += run.Tokens
			if run.Cost != nil {
				g.Cost += *run.Cost
				g.HasCost = true
			}
			if run.CostUnknown {
				g.CostUnknown++
			}
		}

		day, shown := b.day(run.EndedAt)
		if shown {
			stats.Daily[day].Tokens += run.Tokens
			if run.Cost != nil {
				stats.Daily[day].Cost += *run.Cost
				stats.Daily[day].HasCost = true
			}
			if run.CostUnknown {
				stats.Daily[day].CostUnknown++
			}
			stats.Daily[day].Context.add(run)
		}
		switch run.Status {
		case runs.Succeeded:
			stats.Runs.Succeeded++
			if shown {
				stats.Daily[day].Succeeded++
			}
		case runs.Cancelled:
			stats.Runs.Cancelled++
			if shown {
				stats.Daily[day].Cancelled++
			}
		case runs.Waiting:
			// A run that paused at a gate did not fail and does not affect SuccessRate.
		default:
			stats.Runs.Failed++
			if shown {
				stats.Daily[day].Failed++
			}
		}
		if run.StartedAt == nil {
			return
		}
		length := run.EndedAt.Sub(*run.StartedAt).Milliseconds()
		lengths = append(lengths, length)
		b.pipelineLengths[job.Pipeline] = append(b.pipelineLengths[job.Pipeline], length)
		b.repoLengths[job.Repo] = append(b.repoLengths[job.Repo], length)
		b.sourceLengths[job.Origin] = append(b.sourceLengths[job.Origin], length)
		if run.QueuedAt != nil {
			waits = append(waits, run.StartedAt.Sub(*run.QueuedAt).Milliseconds())
		}
	})
	if finished := stats.Runs.Succeeded + stats.Runs.Failed; finished > 0 {
		rate := float64(stats.Runs.Succeeded) / float64(finished)
		stats.SuccessRate = &rate
	}
	stats.RunMillis, stats.WaitMillis = spread(lengths), spread(waits)
}

// countMonth adds up the calendar UTC month so far: spend, tokens, runs with an
// unknown cost, and merged pull requests.
func (b *builder) countMonth() {
	month := MonthSpend{Month: b.monthStart.Format("2006-01")}
	for _, run := range b.ended {
		if _, ok := b.owners[run.JobID]; !ok || run.EndedAt.Before(b.monthStart) {
			continue
		}
		month.Runs++
		month.Tokens += run.Tokens
		if run.Cost != nil {
			month.Cost += *run.Cost
			month.HasCost = true
		}
		if run.CostUnknown {
			month.CostUnknown++
		}
	}
	for _, job := range b.moved {
		if job.MergedAt != nil && !job.MergedAt.Before(b.monthStart) {
			month.MergedPRs++
		}
	}
	if month.MergedPRs > 0 && month.HasCost {
		perPR := month.Cost / float64(month.MergedPRs)
		month.CostPerMergedPR = &perPR
	}
	b.stats.MonthSpend = month
}

// countSteward counts PR Steward automatic retries across jobs created or
// updated in the range and merged pull requests rescued by PR Steward in the range.
func (b *builder) countSteward() {
	for _, job := range b.moved {
		if !job.CreatedAt.Before(b.first) || !job.UpdatedAt.Before(b.first) {
			b.stats.Steward.Retries += job.StewardRetries
		}
		if b.inRange(job.MergedAt) && job.StewardRetries > 0 {
			b.stats.Steward.Rescued++
		}
	}
}

// countPullRequests fills in the pull requests, cycle times and human touches.
// Every number comes from times Jidoka stored: when the job was created,
// when GitHub says its pull request opened and merged, when the first person
// reviewed it, and when someone replied or ran it again.
func (b *builder) countPullRequests() {
	stats := &b.stats
	openedMerged := 0
	var toMerge, toPR, toReview, reviewToMerge []int64
	between := func(from, to time.Time) int64 { return max(to.Sub(from).Milliseconds(), 0) }
	for _, job := range b.moved {
		if b.inRange(job.PROpenedAt) {
			stats.PRs.Opened++
			if job.MergedAt != nil {
				openedMerged++
			}
			if i, ok := b.day(*job.PROpenedAt); ok {
				stats.Daily[i].Opened++
			}
		}
		if !b.inRange(job.MergedAt) {
			continue
		}
		merged := *job.MergedAt
		stats.PRs.Merged++
		stats.Cycle.Merged++
		stats.Touches.Reviews += job.HumanReviews
		b.group(b.pipelines, job.Pipeline).MergedPRs++
		b.group(b.repos, job.Repo).MergedPRs++
		b.group(b.sources, job.Origin).MergedPRs++
		day, shown := b.day(merged)
		if shown {
			stats.Daily[day].Merged++
			stats.Daily[day].Touches += job.HumanReviews
		}
		toMerge = append(toMerge, between(job.CreatedAt, merged))
		if job.PROpenedAt != nil {
			toPR = append(toPR, between(job.CreatedAt, *job.PROpenedAt))
		}
		if job.FirstReviewAt != nil {
			stats.Cycle.Reviewed++
			reviewToMerge = append(reviewToMerge, between(*job.FirstReviewAt, merged))
			if job.PROpenedAt != nil {
				toReview = append(toReview, between(*job.PROpenedAt, *job.FirstReviewAt))
			}
		}
		for _, touch := range b.touches[job.ID] {
			if touch.At.After(merged) {
				continue
			}
			switch touch.Kind {
			case jobs.TouchReply:
				stats.Touches.Replies++
			case jobs.TouchRerun:
				stats.Touches.Reruns++
			default:
				continue
			}
			if shown {
				stats.Daily[day].Touches++
			}
		}
	}
	if stats.PRs.Opened > 0 {
		rate := float64(openedMerged) / float64(stats.PRs.Opened)
		stats.PRs.MergeRate = &rate
	}
	stats.Cycle.ToMerge, stats.Cycle.ToPR = spread(toMerge), spread(toPR)
	stats.Cycle.ToReview, stats.Cycle.ReviewToMerge = spread(toReview), spread(reviewToMerge)
	if stats.Cycle.Merged > 0 {
		perPR := float64(stats.Touches.Replies+stats.Touches.Reruns+stats.Touches.Reviews) / float64(stats.Cycle.Merged)
		stats.Touches.PerPR = &perPR
	}
}

const tripwireReasonPrefix = "Tripwire:"

// countMergeGate summarises merge-gate verdicts recorded on jobs created in
// the range.
func (b *builder) countMergeGate() {
	for _, job := range b.moved {
		if job.CreatedAt.Before(b.first) {
			continue
		}
		decision := strings.ToLower(strings.TrimSpace(job.MergeGate.Decision))
		if decision == "" {
			continue
		}
		risk := strings.ToLower(strings.TrimSpace(job.MergeGate.Risk))
		reason := strings.TrimSpace(job.MergeGate.Reason)

		mg := &b.stats.MergeGate
		mg.Evaluated++
		switch risk {
		case "low":
			mg.LowRisk++
		case "medium":
			mg.MediumRisk++
		case "high":
			mg.HighRisk++
		}
		if decision == "approve" && risk == "low" {
			mg.Approved++
			if (job.PRState == jobs.PRMerged || job.MergedAt != nil) && job.HumanReviews == 0 && job.FirstReviewAt == nil {
				mg.AutoMerged++
			}
			continue
		}
		if strings.HasPrefix(reason, tripwireReasonPrefix) {
			mg.HeldTripwire++
		} else {
			mg.HeldPolicy++
		}
	}
}

// countSteps counts the agent steps that ran, by the day their run ended. A
// step that ran no agent, such as a shell checkout or a revise that had
// nothing to do, records no agents and is left out.
func (b *builder) countSteps() {
	totals := map[string]int{}
	b.eachRun(func(run runstore.EndedRun, _ jobstore.Facts) {
		day, shown := b.day(run.EndedAt)
		for _, stage := range run.AgentStages {
			totals[stage.Name]++
			if shown {
				b.stats.Daily[day].Steps[stage.Name]++
			}
		}
	})
	b.stats.Steps = make([]string, 0, len(totals))
	for name := range totals {
		b.stats.Steps = append(b.stats.Steps, name)
	}
	sort.Slice(b.stats.Steps, func(a, c int) bool {
		if totals[b.stats.Steps[a]] != totals[b.stats.Steps[c]] {
			return totals[b.stats.Steps[a]] > totals[b.stats.Steps[c]]
		}
		return b.stats.Steps[a] < b.stats.Steps[c]
	})
}

func spread(values []int64) Spread {
	if len(values) == 0 {
		return Spread{}
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	median, p90 := percentile(sorted, 50), percentile(sorted, 90)
	return Spread{Median: &median, P90: &p90}
}

func medianFloat(values []float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	rank := (50*len(sorted) + 99) / 100
	median := sorted[max(rank-1, 0)]
	return &median
}

// percentile uses the nearest rank, so it is always a value that was seen.
func percentile(sorted []int64, p int) int64 {
	rank := (p*len(sorted) + 99) / 100
	return sorted[max(rank-1, 0)]
}

// groups lists the most used first, then by name.
func groups(found map[string]*StatsGroup, lengths map[string][]int64) []StatsGroup {
	list := make([]StatsGroup, 0, len(found))
	for name, group := range found {
		group.RunMillis = spread(lengths[name]).Median
		list = append(list, *group)
	}
	sort.Slice(list, func(a, b int) bool {
		if list[a].Total != list[b].Total {
			return list[a].Total > list[b].Total
		}
		return list[a].Name < list[b].Name
	})
	return list
}
