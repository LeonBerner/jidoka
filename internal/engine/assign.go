package engine

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/fleet"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

// Assign gives the runner the oldest queued run it can take, as its hello
// describes it. It returns nil when there is no work.
func (e *Engine) Assign(ctx context.Context, runnerName string, hello runnerv1.Hello) (*runnerv1.RunRequest, error) {
	var assigned *runnerv1.RunRequest
	_, err := e.AssignMany(ctx, runnerName, hello, 1, func(request *runnerv1.RunRequest) { assigned = request })
	return assigned, err
}

// requestBuilders is how many of one claim's run requests are built at once.
// Each reads the database a few times, so a runner given many runs at once
// does not wait for them one after another.
const requestBuilders = 4

// resolved is the config a claimed run runs with, and why it is not its own
// snapshot's, if it is not.
type resolved struct {
	cfg      *runConfig
	fallback error
}

// AssignMany gives the runner up to most of the oldest queued runs it can
// take, as its hello describes it, claimed in one transaction. It returns none
// when there is no work, and may give fewer than most while more are queued.
// It gives each run to give as soon as its request is built, one call at a
// time, and returns how many it gave. It gives every run it claimed and could
// hand over even when it also returns an error, so a claimed run is never left
// to its lease.
//
// Every runner only claims jobs whose effective runs_on labels it advertises
// (an empty runs_on matches any runner), and whose pipeline needs no more
// isolation than it gives. A probed runner, one that said which harnesses it
// has, also gets only jobs whose pipeline's agents it can run.
func (e *Engine) AssignMany(ctx context.Context, runnerName string, hello runnerv1.Hello, most int, give func(*runnerv1.RunRequest)) (int, error) {
	// Many queued runs share a snapshot, so each is resolved once per call.
	memo := map[string]resolved{}
	resolve := func(run runstore.Run) resolved {
		found, ok := memo[run.FactorySnapshot]
		if !ok {
			found.cfg, found.fallback = e.resolveConfig(ctx, run)
			memo[run.FactorySnapshot] = found
		}
		return found
	}
	asking := fleet.Runner{Labels: hello.Labels, Harnesses: hello.Harnesses, Isolation: hello.Isolation, Probed: hello.Probed}
	accept := func(run runstore.Run, job jobstore.Job) bool {
		found := resolve(run)
		// An eval run whose candidate may yet be read waits for it, unclaimed.
		if candidateUnread(job, found.fallback) {
			return false
		}
		return runNeeds(found.cfg, job, run).LackedBy(asking).Count() == 0
	}
	caps, err := e.projectCaps(ctx)
	if err != nil {
		return 0, err
	}
	claims, err := e.Store.ClaimRuns(ctx, runnerName, hello.Harnesses, e.now().Add(LeaseDuration), accept, caps, most)
	if err != nil || len(claims) == 0 {
		return 0, err
	}
	configs := make([]resolved, len(claims))
	for i, claim := range claims {
		e.measured.claimed(claim.Run, e.now())
		configs[i] = resolve(claim.Run)
	}
	failures := make([]error, len(claims))
	builders := make(chan struct{}, requestBuilders)
	var built sync.WaitGroup
	var giving sync.Mutex
	given := 0
	for i := range claims {
		builders <- struct{}{}
		built.Go(func() {
			defer func() { <-builders }()
			request, err := e.runRequest(ctx, claims[i], configs[i], hello)
			failures[i] = err
			if request == nil {
				return
			}
			giving.Lock()
			defer giving.Unlock()
			give(request)
			given++
		})
	}
	built.Wait()
	return given, errors.Join(failures...)
}

// runRequest is what the runner needs to carry out claim's run, or nil when
// the run is refused: the run then fails, and so its job, saying why.
func (e *Engine) runRequest(ctx context.Context, claim jobstore.Claim, claimed resolved, hello runnerv1.Hello) (*runnerv1.RunRequest, error) {
	cfg := claimed.cfg
	if reason := e.startRefusal(ctx, claim.Job); reason != "" {
		return nil, e.refuse(ctx, claim.Run.ID, reason)
	}
	if claimed.fallback != nil && claim.Job.Eval {
		// An eval run with any factory but its candidate would compare nothing.
		return nil, e.refuse(ctx, claim.Run.ID, candidateLost(claimed.fallback))
	}
	if claimed.fallback != nil {
		fmt.Fprintf(e.Log, "jidoka: run %s uses the current factory: %v\n", claim.Run.ID, claimed.fallback)
	}
	pipeline, ok := cfg.factory.Pipeline(claim.Job.Agent)
	if !ok {
		message := missingPipelineMessage(claim.Job.Agent)
		return nil, e.refuse(ctx, claim.Run.ID, message)
	}
	part, ok := runPart(pipeline.WithOverride(claim.Job.Override), claim.Run)
	if !ok {
		message := fmt.Sprintf("Pipeline %q no longer has a merge gate run, so nothing judges the pull request.", claim.Job.Agent)
		return nil, e.refuse(ctx, claim.Run.ID, message)
	}
	budget := jobBudget(claim.Job, pipeline)
	if refused, err := e.refusedForBudget(ctx, claim.Run.ID, claim.Job, budget); refused {
		return nil, err
	}
	timeout := cfg.runTimeout
	if pipeline.Timeout > 0 {
		timeout = pipeline.Timeout
	}
	timeoutMillis := timeout.Milliseconds()
	if claim.Job.RemainingTimeoutMillis != nil {
		if *claim.Job.RemainingTimeoutMillis <= 0 {
			message := "The job had no run timeout left to resume with."
			return nil, e.refuse(ctx, claim.Run.ID, message)
		}
		timeoutMillis = *claim.Job.RemainingTimeoutMillis
	}
	access, failure := runCredentials(ctx, cfg, e.forges(), claim.Job.Repo)
	if failure == "" && access.endpoint.TokenLifetime > 0 {
		if err := pipeline.FitsInAToken(pipeline.Name, cfg.runTimeout, access.endpoint.TokenLifetime); err != nil {
			failure = sentence(err.Error())
		}
	}
	if failure != "" {
		return nil, e.refuse(ctx, claim.Run.ID, failure)
	}
	home, failure := e.homeForRun(ctx, claim.Job, claim.Run)
	if failure != "" {
		return nil, e.refuse(ctx, claim.Run.ID, failure)
	}
	var read []runnerv1.ReadRepository
	if home != nil {
		read = append(read, *home)
	}
	projects, err := e.readProjects(ctx, claim.Job, claim.Run)
	if err != nil {
		return nil, e.refuse(ctx, claim.Run.ID, sentence(fmt.Sprintf("Jidoka could not look up the projects %s may read: %v", claim.Job.Repo, err)))
	}
	read = append(read, projects.read...)
	siblings, err := e.siblingsForRun(ctx, claim.Job, projects.planner, read)
	if err != nil {
		return nil, e.refuse(ctx, claim.Run.ID, sentence(fmt.Sprintf("Jidoka could not read the other linked jobs of this work: %v", err)))
	}
	steps := make([]runnerv1.Step, len(part.Steps))
	for index, step := range part.Steps {
		steps[index] = part.EffectiveStep(step)
	}
	withTraceParents(claim.Job, claim.Run.ID, steps)
	var checkpoint *runnerv1.Checkpoint
	if claim.Run.ResumeFromStep != "" {
		checkpoint, err = e.Runs.Checkpoint(ctx, claim.Run.CheckpointRunID)
		if err != nil {
			message := "Jidoka could not load the saved checkpoint for this run."
			return nil, e.refuse(ctx, claim.Run.ID, message)
		}
	}
	files, err := e.lessonsFiles(ctx, cfg.factory.FilesFor(claim.Job.Repo), part, claim.Job)
	if err != nil {
		return nil, e.refuse(ctx, claim.Run.ID, "Jidoka could not read the lessons this pass starts from.")
	}
	if files, err = e.withReviewHistory(ctx, files, claim.Job.ID); err != nil {
		return nil, e.refuse(ctx, claim.Run.ID, "Jidoka could not read the job's earlier reviews.")
	}
	replayPR, err := e.replayPR(ctx, claim.Job, claim.Run)
	if err != nil {
		return nil, e.refuse(ctx, claim.Run.ID, "Jidoka could not read the job this eval job replays.")
	}
	var inputs map[string]string
	if len(claim.Job.Vars) > 0 {
		inputs = make(map[string]string, len(claim.Job.Vars))
		for name, value := range claim.Job.Vars {
			if name == "repo" {
				continue
			}
			inputs[name] = value
		}
		if len(inputs) == 0 {
			inputs = nil
		}
	}
	var warm *runnerv1.Warm
	// A warm workspace is built at the default branch's tip, which may hold
	// what came after an eval job's base commit.
	if hello.WarmWorkspaces && claim.Job.BaseSHA == "" {
		warm = e.warmFor(ctx, claim.Run.ID, claim.Job.Repo)
	}
	autoMerge, err := e.autoMerges(ctx, claim.Job)
	if err != nil {
		return nil, e.refuse(ctx, claim.Run.ID, "Jidoka could not read whether this project auto-merges.")
	}
	guard := pipeline.PushGuard.Policy()
	request := &runnerv1.RunRequest{
		RunID:          claim.Run.ID,
		JobID:          claim.Job.ID,
		ParentJobID:    claim.Job.ParentJobID,
		MergeSHA:       claim.Job.MergeSHA,
		Pipeline:       pipeline.Name,
		Repository:     claim.Job.Repo,
		Branch:         claim.Job.Branch(),
		BaseBranch:     claim.Job.BaseBranch,
		BaseSHA:        claim.Job.BaseSHA,
		HeadSHA:        claim.Run.Head,
		FailedCheck:    failedCheck(claim.Job, claim.Run.Head),
		ReplayPR:       replayPR,
		StartedBy:      e.startedBy(ctx, claim.Job),
		Vars:           map[string]string{"repo": claim.Job.Repo, "auto_merge": strconv.FormatBool(autoMerge)},
		Inputs:         inputs,
		Prompt:         jobstore.RenderLog(claim.Entries),
		Files:          files,
		Steps:          steps,
		TimeoutMillis:  timeoutMillis,
		GitName:        access.identity.Name,
		GitEmail:       access.identity.Email,
		ForgeKind:      access.endpoint.Kind,
		ForgeAPIURL:    access.endpoint.APIURL,
		ForgeToken:     access.token,
		AgentToken:     access.agent,
		Read:           read,
		Unreadable:     projects.unreadable,
		Siblings:       siblings,
		ResumeFromStep: claim.Run.ResumeFromStep,
		Checkpoint:     checkpoint,
		PushGuard:      &guard,
		PushAllowedBy:  claim.Job.PushAllowedBy,
		Warm:           warm,
		Prices:         cfg.factory.Prices,
		Budget:         budget.Left(claim.Job.Spent),
	}
	if err := e.withLinks(ctx, request, claim.Job, pipeline); err != nil {
		return nil, e.refuse(ctx, claim.Run.ID, "Jidoka could not read the issue this job works on.")
	}
	return request, nil
}
