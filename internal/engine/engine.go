// Package engine moves jobs through their states and hands runs to runners.
package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	lessonstore "github.com/LeonBerner/jidoka/internal/lessons/store"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

const tickInterval = time.Second

// ErrInvalidCompletion means a runner sent a state Jidoka does not know.
var ErrInvalidCompletion = errors.New("invalid run completion")

// ErrPermanentTrigger marks a trigger delivery error that cannot succeed on
// retry (such as an invalid or deleted pipeline), so the outbox drops it after
// logging instead of retrying indefinitely.
var ErrPermanentTrigger = errors.New("permanent trigger failure")

// BotEmail is the commit author email of every agent run.
func BotEmail(handle string) string { return handle + "@users.noreply.github.com" }

// TriggerRequest describes a linked child job created from a parent run's
// trigger step (or on_merge rule).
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
}

// TriggerStarter creates a linked child job idempotently via Intake.
type TriggerStarter func(ctx context.Context, request TriggerRequest) (jobstore.Job, bool, error)

type Options struct {
	Store *jobstore.Store
	// Runs reads the runs the engine queues, hands to runners and ends.
	Runs *runstore.Store
	// Snapshots keeps the factory snapshot each run is queued with.
	Snapshots *factory.Store
	// Fleet says which runners are online, and what they offer, when a queued
	// run waited too long for one.
	Fleet      *fleet.Store
	Factory    *factory.Factory
	RunTimeout time.Duration
	// QueueTimeout is how long a run may wait for a runner before it fails its
	// job, for a pipeline whose queue_timeout does not say. Zero waits without
	// limit.
	QueueTimeout time.Duration
	Handle       string
	// AutoMerge reaches every step as JIDOKA_AUTO_MERGE, true or false.
	// A pull request merges only when it is true, whatever a step says.
	AutoMerge bool
	// StewardRetries is how many times PR Steward automatically requeues a job
	// on the same branch when its pull request fails CI or hits a merge
	// conflict, for a pipeline whose retry: block does not say. Zero disables
	// automatic steward retries for those pipelines.
	StewardRetries int
	// Forges reach the code hosts: they find each job's pull request, watch
	// and merge it, read who reviewed it, post messages, and give runs their
	// tokens and git identity. Without them, no pull request is tracked or
	// merged and runs use the runner's own credentials.
	Forges forge.Forges
	// NotifyWebhook, when set, is the URL a job that pauses at an approval
	// gate, opens a pull request that waits for a person, or fails is posted to.
	NotifyWebhook string
	// WebhookClient posts to NotifyWebhook. Without one, a client that gives
	// up after ten seconds does.
	WebhookClient *http.Client
	// Trigger, when set, starts linked child jobs requested by trigger steps.
	Trigger TriggerStarter
	// Trackers lists the issue trackers that are configured now, so a reload that
	// changes them applies to the next delivery. Without it, no tracker is told anything.
	Trackers func() []tracker.Tracker
	// ProjectCaps says how many of each project's jobs may run at once, read
	// at each claim so a change applies to the next one. Without it, no project
	// has a cap.
	ProjectCaps func(context.Context) (jobstore.ProjectCaps, error)
	// Traces, when set, receives the spans of traced jobs, which the outbox hands it. Without
	// one, a traced job's trace rows wait (ADR 0011).
	Traces SpanExporter
	// Lessons keeps the lessons a lessons pass reads and decides. Without it,
	// a lessons pass reads no corrections and records nothing.
	Lessons *lessonstore.Store
	// MayStartJobs reports whether the person with a forge login may start
	// jobs, so their corrections count. Without it, none count.
	MayStartJobs func(ctx context.Context, login string) (bool, error)
	// Writer says whom a comment on a pull request of repo counts as, by the
	// account that wrote it. An error means it cannot tell now, so nothing is
	// done about any comment until a later look. Without it, no comment counts.
	Writer func(ctx context.Context, repo forge.RepoRef, account forge.Account) (ship.Writer, error)
	// PublicURL, when set, links triggered child jobs back to their parent job.
	PublicURL string
	// PRInterval is the time between checks of open pull requests.
	PRInterval time.Duration
	// Clock tells the time the outbox worker claims and retries rows by. Without one,
	// the time of day does.
	Clock func() time.Time
	Log   io.Writer
}

type Engine struct {
	Options
	mu sync.RWMutex
	// current is the config new runs are queued with. It is derived from the
	// factory and run settings in Options, so currentConfig rebuilds it when
	// they change, and Reload only has to change them.
	current *runConfig
	configs configCache
	now     func() time.Time
	// wake asks the delivery loop to look for due rows now, instead of at its next tick.
	wake chan struct{}
	// recheck is the longest a job's workflow waits before Advance looks at
	// the job again, so a job whose wake was lost still moves.
	recheck time.Duration
	// jobChanged, when set, hears of each job the engine changed outside the
	// job's workflow, so the durable orchestrator wakes the workflow.
	jobChanged func(jobID string)
	// comments remembers the pull requests whose comments were read.
	comments commentReads
	// warm remembers each repository's setup, and warmTimeout bounds reading
	// it for a run.
	warm        warmReads
	warmTimeout time.Duration
}

func New(options Options) *Engine {
	if options.Log == nil {
		options.Log = io.Discard
	}
	now := options.Clock
	if now == nil {
		now = time.Now
	}
	return &Engine{Options: options, now: now, recheck: LeaseDuration, wake: make(chan struct{}, 1), warmTimeout: warmReadTimeout}
}

func (e *Engine) autoMerge() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.AutoMerge
}

func (e *Engine) stewardRetries() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.StewardRetries
}

func (e *Engine) forges() forge.Forges {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.Forges
}

// projectCaps is how many of each project's jobs may run at once now.
func (e *Engine) projectCaps(ctx context.Context) (jobstore.ProjectCaps, error) {
	if e.ProjectCaps == nil {
		return nil, nil
	}
	return e.ProjectCaps(ctx)
}

func (e *Engine) currentFactory() *factory.Factory {
	return e.currentConfig().factory
}

// Reload swaps the factory and settings that runs queued from now on use.
// Runs already queued keep the ones they were queued with, and their queue
// timeout. Forges and steward retries are live: they apply to every run at once.
func (e *Engine) Reload(loaded *factory.Factory, runTimeout, queueTimeout time.Duration, handle string, autoMerge bool, stewardRetries int, forges forge.Forges) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.Factory = loaded
	e.RunTimeout = runTimeout
	e.QueueTimeout = queueTimeout
	e.Handle = handle
	e.AutoMerge = autoMerge
	e.StewardRetries = stewardRetries
	e.Forges = forges
}

// serve delivers the outbox, and expires lost leases every second, until ctx
// ends. Delivery has its own loop, so a slow target cannot delay leases.
func (e *Engine) serve(ctx context.Context) {
	delivered := make(chan struct{})
	go func() { e.runDeliveries(ctx); close(delivered) }()
	defer func() { <-delivered }()
	ticker := time.NewTicker(tickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := e.expireLeases(ctx); err != nil && ctx.Err() == nil {
				fmt.Fprintf(e.Log, "jidoka: engine: %v\n", err)
			}
		}
	}
}

// advance queues a run for a working job that has none, once the backoff of
// the retry it waits for has passed. queueRun is its one caller.
func (e *Engine) advance(ctx context.Context, job jobstore.Job) error {
	if _, waits := e.waitsToRetry(job); waits {
		return nil
	}
	cfg := e.currentConfig()
	var err error
	if job.Eval {
		// An eval job runs every time with the candidate factory it was made for.
		if cfg, err = e.configByHash(ctx, job.FactorySnapshot); err != nil {
			if reason := candidateLost(err); reason != "" {
				return e.cannotRun(ctx, job.ID, reason)
			}
			return err
		}
	}
	pipeline, ok := cfg.factory.Pipeline(job.Agent)
	if !ok {
		return e.cannotRun(ctx, job.ID, missingPipelineMessage(job.Agent))
	}
	if err := e.collectLessons(ctx, pipeline, job); err != nil {
		return err
	}
	// The job can leave working between the listing and here. Then there is nothing to run.
	var snapshot jobstore.Snapshot
	if cfg.hash != "" {
		snapshot = e.Snapshots.ForRun(cfg.hash, cfg.body)
	}
	if _, err = e.Store.QueueRun(ctx, job.ID, runnerv1.StepsHarness, snapshot, e.queueTimeout(pipeline)); errors.Is(err, jobs.ErrNotWorking) {
		return nil
	}
	return err
}

func missingPipelineMessage(pipeline string) string {
	return fmt.Sprintf("Pipeline %q is not in the factory.", pipeline)
}

// EffectiveRunsOn returns the host labels a job requires: the pipeline's
// runs_on and the job's own, sorted. A job's labels only add to its
// pipeline's, so whoever starts a job cannot move it to runners the pipeline
// does not name.
func EffectiveRunsOn(pipeline factory.Pipeline, jobRunsOn []string) []string {
	labels := slices.Concat(pipeline.RunsOn, jobRunsOn)
	slices.Sort(labels)
	return slices.Compact(labels)
}

// Assign gives the runner the oldest queued run it can take, as its hello
// describes it. It returns nil when there is no work.
//
// Every runner only claims jobs whose effective runs_on labels it advertises
// (an empty runs_on matches any runner), and whose pipeline needs no more
// isolation than it gives. A probed runner, one that said which harnesses it
// has, also gets only jobs whose pipeline's agents it can run.
func (e *Engine) Assign(ctx context.Context, runnerName string, hello runnerv1.Hello) (*runnerv1.RunRequest, error) {
	// Many queued runs share a snapshot, so each is resolved once per call.
	type resolved struct {
		cfg      *runConfig
		fallback error
	}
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
		return nil, err
	}
	claim, err := e.Store.ClaimRun(ctx, runnerName, hello.Harnesses, e.now().Add(LeaseDuration), accept, caps)
	if err != nil || claim == nil {
		return nil, err
	}
	claimed := resolve(claim.Run)
	cfg := claimed.cfg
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
	part, ok := runPart(pipeline.WithOverride(claim.Job.Harness, claim.Job.Model), claim.Run)
	if !ok {
		message := fmt.Sprintf("Pipeline %q no longer has a merge gate run, so nothing judges the pull request.", claim.Job.Agent)
		return nil, e.refuse(ctx, claim.Run.ID, message)
	}
	timeout := cfg.runTimeout
	if pipeline.Timeout > 0 {
		timeout = pipeline.Timeout
	}
	timeoutMillis := timeout.Milliseconds()
	if claim.Job.RemainingTimeoutMillis != nil {
		if *claim.Job.RemainingTimeoutMillis <= 0 {
			message := "The job ran out of its run timeout budget before resuming."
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
	issue, err := e.Store.IssueRef(ctx, claim.Job)
	if err != nil {
		return nil, e.refuse(ctx, claim.Run.ID, "Jidoka could not read the issue this job works on.")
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
	guard := pipeline.PushGuard.Policy()
	return &runnerv1.RunRequest{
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
		ReplayPR:       replayPR,
		Issue:          issue,
		Vars:           map[string]string{"repo": claim.Job.Repo, "auto_merge": strconv.FormatBool(cfg.autoMerge)},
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
		ResumeFromStep: claim.Run.ResumeFromStep,
		Checkpoint:     checkpoint,
		PushGuard:      &guard,
		PushAllowedBy:  claim.Job.PushAllowedBy,
		Warm:           warm,
	}, nil
}

// runAccess is how a run reaches its repository's forge: the token, the git
// identity it commits as, and the forge's endpoint.
type runAccess struct {
	token    string
	identity forge.Identity
	endpoint forge.Endpoint
}

// runCredentials is how a run of repo reaches its forge, or why the run must
// fail. Without a forge token, the runner uses its own; without a forge
// identity, the run commits as the handle.
func runCredentials(ctx context.Context, cfg *runConfig, forges forge.Forges, repo string) (runAccess, string) {
	access := runAccess{identity: forge.Identity{Name: cfg.handle, Email: BotEmail(cfg.handle)}}
	if forges == nil {
		return access, ""
	}
	host, ref, err := forges.Resolve(repo)
	if err != nil {
		return runAccess{}, sentence(fmt.Sprintf("Jidoka cannot reach the repository: %v", err))
	}
	access.endpoint = host.Endpoint()
	token, err := host.StepToken(ctx, ref)
	switch {
	case errors.Is(err, forge.ErrNoStepToken):
	case err != nil:
		return runAccess{}, sentence(fmt.Sprintf("Jidoka could not get a token for %s: %v", ref.Host, err))
	default:
		access.token = token
	}
	found, err := host.Identity(ctx)
	switch {
	case errors.Is(err, forge.ErrNoIdentity):
	case err != nil:
		return runAccess{}, sentence(fmt.Sprintf("Jidoka could not look up its bot account on %s: %v", ref.Host, err))
	default:
		access.identity = found
	}
	return access, ""
}

// ErrNoGitHubApp means the control plane has no GitHub App to make tokens with.
var ErrNoGitHubApp = errors.New("the control plane has no GitHub App, so runs use the runner's GH_TOKEN")

// RunToken makes a new token for an active run's repository, and nothing
// else, so a run can last longer than one token.
func (e *Engine) RunToken(ctx context.Context, runID string) (string, error) {
	forges := e.forges()
	if forges == nil {
		return "", ErrNoGitHubApp
	}
	run, err := e.Runs.Get(ctx, runID)
	if err != nil {
		return "", err
	}
	if run.Status != runs.Running {
		return "", runstore.ErrNotActive
	}
	job, err := e.Store.Job(ctx, run.JobID)
	if err != nil {
		return "", err
	}
	host, ref, err := forges.Resolve(job.Repo)
	if err != nil {
		return "", err
	}
	token, err := host.StepToken(ctx, ref)
	if errors.Is(err, forge.ErrNoStepToken) {
		return "", ErrNoGitHubApp
	}
	return token, err
}

// Heartbeat renews a run's lease and reports whether the runner should stop it.
func (e *Engine) Heartbeat(ctx context.Context, runID string) (bool, error) {
	return e.Store.RenewLease(ctx, runID, e.now().Add(LeaseDuration))
}

// Complete records the end of a run and applies its row of the state table.
func (e *Engine) Complete(ctx context.Context, runID string, completion runnerv1.Completion) error {
	runStatus := runs.State(completion.State)
	if !runStatus.Reportable() {
		return fmt.Errorf("%w: unknown state %q", ErrInvalidCompletion, completion.State)
	}
	if len(completion.Patch) > runnerv1.MaxPatchBytes {
		return fmt.Errorf("%w: the patch is larger than %d bytes", ErrInvalidCompletion, runnerv1.MaxPatchBytes)
	}
	if completion.Checkpoint != nil && completion.Checkpoint.SizeBytes() > runnerv1.MaxPatchBytes {
		return fmt.Errorf("%w: the checkpoint is larger than %d bytes", ErrInvalidCompletion, runnerv1.MaxPatchBytes)
	}
	if len(completion.GateDetails) > runnerv1.MaxControlFileBytes {
		return fmt.Errorf("%w: gate details is larger than %d bytes", ErrInvalidCompletion, runnerv1.MaxControlFileBytes)
	}
	if completion.Change != nil {
		if err := completion.Change.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidCompletion, err)
		}
	}
	if completion.Route != nil {
		if err := completion.Route.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidCompletion, err)
		}
	}
	if completion.Holdout != nil {
		if err := completion.Holdout.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidCompletion, err)
		}
	}
	if completion.PushHeld != nil {
		if err := completion.PushHeld.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidCompletion, err)
		}
	}
	for _, trig := range completion.Triggers {
		if strings.TrimSpace(trig.Step) == "" || strings.TrimSpace(trig.Pipeline) == "" {
			return fmt.Errorf("%w: trigger step and pipeline are required", ErrInvalidCompletion)
		}
	}
	reason := completion.Error
	report := completion.Report
	if report != nil {
		if err := report.Validate(); err != nil {
			reason, report = err.Error(), nil
		}
	}
	var pr *forge.PR
	var err error
	if runStatus != runs.Waiting {
		pr, err = e.findPR(ctx, runID)
		if err != nil {
			return err
		}
	}
	var remainingTimeoutMillis *int64
	var gateStepName string
	var gate *runnerv1.Gate
	loadedRun, err := e.Runs.Get(ctx, runID)
	if err != nil {
		return err
	}
	cfg := e.configForRun(ctx, loadedRun)
	runFac := cfg.factory
	loadedJob, err := e.Store.Job(ctx, loadedRun.JobID)
	if err != nil {
		return err
	}
	if loadedRun.Head != "" {
		// A merge gate run starts over at its head, so nothing resumes from it.
		completion.Checkpoint = nil
	}
	if loadedRun.Head == "" || !loadedJob.Eval {
		// Only an eval job's merge gate run runs held-out tests: any other
		// run's holdout.json came from a step the eval tries.
		completion.Holdout = nil
	}
	if runStatus == runs.Waiting {
		gateStepName = completion.GateStep
		if gateStepName == "" && completion.Checkpoint != nil {
			gateStepName = completion.Checkpoint.FailedStep
		}
		if gateStepName == "" {
			for _, stage := range completion.Stages {
				if stage.State == runnerv1.StageWaiting {
					gateStepName = stage.Name
					break
				}
			}
		}
		gate = lookupGateIn(runFac, loadedJob.Agent, gateStepName)
		remainingTimeoutMillis = e.remainingBudgetMillisFor(cfg, loadedRun, loadedJob)
	}
	var reviews *jobs.Reviews
	if pr != nil && pr.Merged {
		mergedAt := pr.ChangedAt
		if mergedAt.IsZero() {
			mergedAt = e.now()
		}
		if reviews, err = e.readReviews(ctx, runID, pr.Number, mergedAt); err != nil {
			return err
		}
	}
	runReport := report
	if runStatus == runs.Succeeded {
		runReport = reached(report, pr)
	}
	failedStep := completion.FailedStep
	if runStatus == runs.Failed || runStatus == runs.TimedOut {
		if failedStep == "" && completion.Checkpoint != nil {
			failedStep = completion.Checkpoint.FailedStep
		}
		if failedStep == "" {
			for _, stage := range completion.Stages {
				if state := runs.State(stage.State); state == runs.Failed || state == runs.TimedOut {
					failedStep = stage.Name
					break
				}
			}
		}
	}
	var stepTriggers []jobstore.Trigger
	var onMergeTriggers []jobstore.Trigger
	wantStepTriggers := len(completion.Triggers) > 0 && (runStatus == runs.Succeeded || runStatus == runs.Waiting)
	wantOnMerge := pr != nil && pr.Merged && runStatus == runs.Succeeded
	if wantStepTriggers || wantOnMerge {
		if loadedRun.Status == runs.Running && !loadedRun.CancelRequested && loadedJob.State == jobs.Working {
			if wantStepTriggers {
				stepTriggers = e.resolveTriggers(ctx, runFac, loadedJob, loadedRun, runStatus, gateStepName, completion.Triggers)
			}
			if wantOnMerge {
				onMergeTriggers = e.resolveOnMerge(ctx, runFac, loadedJob, pr.MergeSHA)
			}
		}
	}
	ended := jobs.RunEnded{Report: report, Reason: reason, PatchSaved: len(completion.Patch) > 0, Reviews: reviews, Retry: e.retryPolicies(runFac, loadedJob.Agent)}
	if runStatus == runs.Failed && completion.PushHeld != nil {
		ended.PushHeld = &jobs.PushHeld{Step: failedStep, Findings: completion.PushHeld.Findings}
	}
	if runStatus == runs.Waiting {
		ended.Gate = &jobs.Pause{Step: gateStepName, Details: completion.GateDetails}
		if gate != nil {
			ended.Gate.Message = gate.Message
			ended.Gate.Timeout = time.Duration(gate.TimeoutMillis) * time.Millisecond
		}
		ended.Budget = remainingTimeoutMillis
	}
	if pr != nil {
		ended.PR = &jobs.PR{Number: pr.Number, Closed: pr.Closed, Merged: pr.Merged, OpenedAt: pr.OpenedAt, ChangedAt: pr.ChangedAt}
		if loadedJob.IssueNumber != 0 {
			ended.PRLink = e.forges().PRURL(loadedJob.Repo, pr.Number)
		}
	}
	if runStatus == runs.Succeeded && loadedRun.Head == "" && pr != nil && !pr.Closed && !pr.Merged {
		if ended.MergeGateHead, err = e.mergeGateHead(ctx, runFac, loadedJob, pr.Number); err != nil {
			return err
		}
	}
	// Only a merge gate run hands its pull request over: a run that started
	// fresh at the head it judged.
	if completion.Ship != nil && loadedRun.Head != "" {
		if handed := handedOverShip(runFac, loadedJob.Agent, completion.Ship, loadedRun.Head); handed != nil {
			ended.Handover = &jobs.Handover{Watch: e.startWatch(*handed), MergeGate: mergeGateOf(*handed)}
		}
	}
	if runStatus == runs.Succeeded && loadedRun.Status == runs.Running {
		if err := e.applyLessons(ctx, runFac, loadedJob, completion.LessonGroups); err != nil {
			return err
		}
	}
	ended.StepTriggers, ended.MergeTriggers = len(stepTriggers) > 0, len(onMergeTriggers) > 0
	_, moved, err := e.Store.CompleteRun(ctx, runstore.Completion{RunID: runID, Status: runStatus, Report: runReport, Tokens: completion.Tokens, Cost: completion.Cost, Stages: completion.Stages, Patch: completion.Patch, FailedStep: failedStep, Checkpoint: completion.Checkpoint, Change: completion.Change, Route: completion.Route, Holdout: completion.Holdout}, ended, stepTriggers, onMergeTriggers)
	if moved {
		e.changed(loadedJob.ID)
	}
	if err == nil && completion.Warm != "" {
		e.logWarm(runID, completion.Warm)
	}
	return err
}

func pipelineStepIndex(steps []runnerv1.Step, name string) int {
	for i, step := range steps {
		if step.Name == name {
			return i
		}
	}
	return -1
}

func (e *Engine) resolveTriggers(ctx context.Context, fac *factory.Factory, parent jobstore.Job, run runstore.Run, runStatus runs.State, gateStepName string, triggers []runnerv1.TriggerRequest) []jobstore.Trigger {
	if len(triggers) == 0 {
		return nil
	}
	if fac == nil {
		fmt.Fprintf(e.Log, "jidoka: ignoring triggers for job %s run %s: factory is not configured\n", parent.ID, run.ID)
		return nil
	}
	pipeline, ok := fac.Pipeline(parent.Agent)
	if !ok {
		fmt.Fprintf(e.Log, "jidoka: ignoring triggers for job %s run %s: parent pipeline %q not found\n", parent.ID, run.ID, parent.Agent)
		return nil
	}
	// A run may report only the trigger steps it carries out.
	part, ok := runPart(pipeline, run)
	if !ok {
		fmt.Fprintf(e.Log, "jidoka: ignoring triggers for job %s run %s: pipeline %q has no merge gate run\n", parent.ID, run.ID, parent.Agent)
		return nil
	}
	minStepIdx := 0
	if run.ResumeFromStep != "" {
		minStepIdx = pipelineStepIndex(part.Steps, run.ResumeFromStep)
		if minStepIdx < 0 {
			fmt.Fprintf(e.Log, "jidoka: ignoring triggers for job %s run %s: resume step %q not in pipeline %q\n", parent.ID, run.ID, run.ResumeFromStep, parent.Agent)
			return nil
		}
	}
	maxStepIdx := len(part.Steps)
	for i := minStepIdx; i < len(part.Steps); i++ {
		if part.Steps[i].Gate != nil {
			maxStepIdx = i
			break
		}
	}
	if runStatus == runs.Waiting {
		gateIdx := pipelineStepIndex(part.Steps, gateStepName)
		if gateStepName == "" || gateIdx < minStepIdx || gateIdx >= len(part.Steps) || part.Steps[gateIdx].Gate == nil {
			fmt.Fprintf(e.Log, "jidoka: ignoring triggers for job %s run %s: waiting gate step %q not declared in pipeline %q\n", parent.ID, run.ID, gateStepName, parent.Agent)
			return nil
		}
		if gateIdx != maxStepIdx {
			fmt.Fprintf(e.Log, "jidoka: ignoring triggers for job %s run %s: waiting gate step %q skipped earlier gate %q in pipeline %q\n", parent.ID, run.ID, gateStepName, part.Steps[maxStepIdx].Name, parent.Agent)
			return nil
		}
	}
	allowed := make(map[string]*runnerv1.Trigger)
	for _, step := range part.Steps[minStepIdx:maxStepIdx] {
		if step.Trigger != nil {
			allowed[step.Name] = step.Trigger
		}
	}

	var promptLoaded bool
	prompt := parent.Title
	parentURL := e.jobURL(parent.ID)
	seen := make(map[string]struct{}, len(triggers))
	var pending []jobstore.Trigger
	for _, trig := range triggers {
		if _, dup := seen[trig.Step]; dup {
			continue
		}
		seen[trig.Step] = struct{}{}
		declared, ok := allowed[trig.Step]
		if !ok {
			fmt.Fprintf(e.Log, "jidoka: ignoring unauthorized trigger step %q for job %s run %s (pipeline %q)\n", trig.Step, parent.ID, run.ID, parent.Agent)
			continue
		}
		if trig.Pipeline != declared.Pipeline || !maps.Equal(trig.Vars, declared.Vars) {
			fmt.Fprintf(e.Log, "jidoka: ignoring mismatched trigger step %q for job %s run %s (got pipeline %q, want %q)\n", trig.Step, parent.ID, run.ID, trig.Pipeline, declared.Pipeline)
			continue
		}
		targetPipeline, ok := fac.Pipeline(declared.Pipeline)
		if !ok {
			fmt.Fprintf(e.Log, "jidoka: ignoring trigger step %q for job %s run %s: target pipeline %q not found\n", trig.Step, parent.ID, run.ID, declared.Pipeline)
			continue
		}
		if !promptLoaded {
			prompt = e.Store.Request(ctx, parent)
			promptLoaded = true
		}
		childVars := buildChildVars(parent.Vars, targetPipeline, declared.Vars)
		pending = append(pending, jobstore.Trigger{
			SourceKey:   "trigger:" + run.ID + ":" + trig.Step,
			ParentJobID: parent.ID,
			Pipeline:    declared.Pipeline,
			Repo:        parent.Repo,
			Prompt:      prompt,
			Vars:        childVars,
			SourceURL:   parentURL,
			CreatedBy:   jobstore.OriginTrigger,
		})
	}
	return pending
}

func (e *Engine) hasOnMerge(pipelineName string) bool {
	fac := e.currentFactory()
	if fac == nil {
		return false
	}
	pipeline, ok := fac.Pipeline(pipelineName)
	return ok && len(pipeline.OnMerge) > 0
}

func (e *Engine) resolveOnMerge(ctx context.Context, fac *factory.Factory, parent jobstore.Job, mergeSHA string) []jobstore.Trigger {
	if parent.State == jobs.Cancelled || fac == nil {
		return nil
	}
	parentPipeline, ok := fac.Pipeline(parent.Agent)
	if !ok || len(parentPipeline.OnMerge) == 0 {
		return nil
	}
	prompt := e.Store.Request(ctx, parent)
	parentURL := e.jobURL(parent.ID)
	sha := strings.TrimSpace(mergeSHA)
	var pending []jobstore.Trigger
	for idx, spec := range parentPipeline.OnMerge {
		targetPipeline, ok := fac.Pipeline(spec.Pipeline)
		if !ok {
			fmt.Fprintf(e.Log, "jidoka: ignoring on_merge[%d] for job %s: target pipeline %q not found\n", idx, parent.ID, spec.Pipeline)
			continue
		}
		childVars := buildChildVars(parent.Vars, targetPipeline, spec.Vars)
		pending = append(pending, jobstore.Trigger{
			SourceKey:   fmt.Sprintf("on_merge:%s:%d:%s", parent.ID, idx, spec.Pipeline),
			ParentJobID: parent.ID,
			Pipeline:    spec.Pipeline,
			Repo:        parent.Repo,
			Prompt:      prompt,
			Vars:        childVars,
			MergeSHA:    sha,
			SourceURL:   parentURL,
			CreatedBy:   jobstore.OriginTrigger,
		})
	}
	return pending
}

// jobURL links to a job's page, or is empty when there is no public URL.
func (e *Engine) jobURL(jobID string) string {
	if base := strings.TrimRight(strings.TrimSpace(e.PublicURL), "/"); base != "" {
		return base + "/#/jobs/" + url.PathEscape(jobID)
	}
	return ""
}

func buildChildVars(parentVars map[string]string, targetPipeline factory.Pipeline, overrideVars map[string]string) map[string]string {
	childVars := make(map[string]string)
	for name, value := range parentVars {
		if _, hasInput := targetPipeline.Inputs[name]; hasInput {
			childVars[name] = value
		}
	}
	maps.Copy(childVars, overrideVars)
	if len(childVars) == 0 {
		return nil
	}
	return childVars
}

func lookupGateIn(fac *factory.Factory, pipelineName, stepName string) *runnerv1.Gate {
	if stepName == "" || fac == nil {
		return nil
	}
	pipeline, ok := fac.Pipeline(pipelineName)
	if !ok {
		return nil
	}
	for _, step := range pipeline.Steps {
		if step.Name == stepName && step.Gate != nil {
			copied := *step.Gate
			return &copied
		}
	}
	return nil
}

func (e *Engine) remainingBudgetMillisFor(cfg *runConfig, run runstore.Run, job jobstore.Job) *int64 {
	if run.StartedAt == nil {
		return nil
	}
	var budget int64
	if job.RemainingTimeoutMillis != nil {
		budget = *job.RemainingTimeoutMillis
	} else {
		timeout := cfg.runTimeout
		if cfg.factory != nil {
			if pipeline, ok := cfg.factory.Pipeline(job.Agent); ok && pipeline.Timeout > 0 {
				timeout = pipeline.Timeout
			}
		}
		budget = timeout.Milliseconds()
		if budget <= 0 {
			return nil
		}
	}
	elapsed := max(e.now().Sub(*run.StartedAt).Milliseconds(), 0)
	remaining := max(budget-elapsed, 0)
	return &remaining
}

// cannotRun fails a working job that the control plane cannot run at all.
func (e *Engine) cannotRun(ctx context.Context, jobID, reason string) error {
	_, _, err := e.Store.Apply(ctx, jobID, jobs.CannotRun{Reason: reason})
	return err
}

// refuse ends a claimed run before it starts, failing its job with reason.
func (e *Engine) refuse(ctx context.Context, runID, reason string) error {
	job, moved, err := e.Store.CompleteRun(ctx, runstore.Completion{RunID: runID, Status: runs.Failed}, jobs.RunEnded{Refused: reason}, nil, nil)
	if moved {
		e.changed(job.ID)
	}
	return err
}

func (e *Engine) setShipping(ctx context.Context, listed jobstore.Job, shipped jobstore.Shipped) error {
	_, _, err := e.Store.SetShipping(ctx, listed, shipped)
	return err
}

// sentence ends text with a full stop, unless it has one, so another can follow.
func sentence(text string) string {
	text = strings.TrimSpace(text)
	if strings.HasSuffix(text, ".") || strings.HasSuffix(text, "…") {
		return text
	}
	return text + "."
}

// reached labels a run's report with what its pull request reached when the
// run ended. A step that opens or merges a pull request reports no change,
// because only the control plane can see what became of it.
func reached(report *runnerv1.Report, pr *forge.PR) *runnerv1.Report {
	if report == nil || report.Outcome != runnerv1.OutcomeNoChange || pr == nil {
		return report
	}
	labelled := *report
	switch {
	case pr.Merged:
		labelled.Outcome = runnerv1.OutcomeMerged
	case !pr.Closed:
		labelled.Outcome = runnerv1.OutcomePRReady
	}
	return &labelled
}

// findPR looks up the job's PR after an agent run. An error is returned to
// the runner, which retries, so a passing GitHub failure cannot lose a report.
func (e *Engine) findPR(ctx context.Context, runID string) (*forge.PR, error) {
	if e.forges() == nil {
		return nil, nil
	}
	run, err := e.Runs.Get(ctx, runID)
	if err != nil {
		return nil, err
	}
	if run.Kind != runstore.KindAgent || run.Status != runs.Running {
		return nil, nil
	}
	job, err := e.Store.Job(ctx, run.JobID)
	if err != nil {
		return nil, err
	}
	pr, err := e.lookUpPR(ctx, job)
	if err != nil || pr == nil {
		return nil, err
	}
	// Every run of a job reuses the same branch. When a rerun or reply
	// cleared an already-merged or closed PR, ignore that historical PR (and
	// any older one) unless it is currently attached or open again.
	if (pr.Closed || pr.Merged) && pr.Number != job.PRNumber && pr.Number <= job.PreviousPRNumber {
		return nil, nil
	}
	return pr, nil
}

// readReviews reads the reviews of a run's merged pull request up to mergedAt.
// Nil means they were not read.
func (e *Engine) readReviews(ctx context.Context, runID string, number int, mergedAt time.Time) (*jobs.Reviews, error) {
	if e.forges() == nil {
		return nil, nil
	}
	run, err := e.Runs.Get(ctx, runID)
	if err != nil {
		return nil, err
	}
	job, err := e.Store.Job(ctx, run.JobID)
	if err != nil {
		return nil, err
	}
	reviews, err := e.humanReviews(ctx, job.Repo, number, mergedAt)
	if err != nil {
		return nil, err
	}
	return &reviews, nil
}
