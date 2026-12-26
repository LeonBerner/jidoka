package runner

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

const noSteps = "the pipeline has no steps"

func RunSteps(ctx context.Context, request runnerv1.RunRequest, workspace Workspace, dataDirectory string) runnerv1.Completion {
	if !runnerv1.ValidRunID(request.RunID) {
		return runnerv1.Completion{State: StateFailed, Error: fmt.Sprintf("invalid run ID %q", request.RunID)}
	}
	if len(request.Steps) == 0 {
		return runnerv1.Completion{State: StateFailed, Error: noSteps}
	}
	if err := createDurableDirectory(filepath.Join(dataDirectory, "runs", request.RunID)); err != nil {
		return runnerv1.Completion{State: StateFailed, Error: fmt.Sprintf("create run directory: %v", err)}
	}
	// Every step appends to one event log, so the sequence numbers stay
	// continuous for the whole run.
	log, err := newEventLogForSteps(EventsPath(dataDirectory, request.RunID), len(request.Steps))
	if err != nil {
		return runnerv1.Completion{State: StateFailed, Error: err.Error()}
	}
	log.opening = workspace.Warm

	run := stepsRun{
		request:       request,
		workspace:     workspace,
		dataDirectory: dataDirectory,
		log:           log,
		secrets:       workspace.secretValues(),
		output:        runnerv1.Completion{State: StateSucceeded, Stages: stagesOf(request.Steps)},
		resumeIndex:   -1,
		checkoutIndex: -1,
		spend:         runSpend{budget: request.Budget},
		reviews:       reviewLog{workspace: workspace},
	}
	if request.ResumeFromStep != "" {
		run.resumeIndex = stepIndex(request.Steps, request.ResumeFromStep)
		if run.resumeIndex < 0 {
			_ = log.close()
			return runnerv1.Completion{State: StateFailed, Error: fmt.Sprintf("resume step %q is not in the pipeline", request.ResumeFromStep), Stages: run.output.Stages}
		}
		run.checkoutIndex = stepIndex(request.Steps, "checkout")
	}
	// With no checkout step, the repository can only be a warm workspace.
	if stepIndex(request.Steps, "checkout") < 0 {
		run.noteBase()
	}
	run.deadline = time.Now().Add(time.Duration(request.TimeoutMillis) * time.Millisecond)
	for index := range request.Steps {
		if !run.step(ctx, index) {
			break
		}
	}
	return run.finish()
}

func stagesOf(steps []runnerv1.Step) []runnerv1.StageResult {
	stages := make([]runnerv1.StageResult, len(steps))
	for index, step := range steps {
		kind := "step"
		switch {
		case step.Gate != nil:
			kind = "gate"
		case step.Trigger != nil:
			kind = "trigger"
		}
		stages[index] = runnerv1.StageResult{Name: step.Name, Kind: kind, State: runnerv1.StageSkipped}
	}
	return stages
}

// stepsRun is a run between its first step and its completion.
type stepsRun struct {
	request       runnerv1.RunRequest
	workspace     Workspace
	dataDirectory string
	log           *eventLog
	deadline      time.Time
	// secrets are the values at the start. A fresh token is in
	// workspace.secretValues only.
	secrets []string
	output  runnerv1.Completion

	// Each index is -1 in a run that does not resume.
	resumeIndex, checkoutIndex int
	restored                   bool
	base                       *gateBase
	baseErr                    error
	// allowed has the hash of each secret that a person allowed.
	allowed []string

	spend      runSpend
	causes     causeReader
	reviews    reviewLog
	handedOver *runnerv1.Ship
}

// step reports whether the run goes on to the next step.
func (r *stepsRun) step(ctx context.Context, index int) bool {
	step, entry := r.request.Steps[index], &r.output.Stages[index]
	if index < r.resumeIndex && index != r.checkoutIndex {
		entry.Outcome = runnerv1.StageOutcomeResumed
		return true
	}
	if index == r.resumeIndex && !r.restore(ctx) {
		return false
	}
	switch {
	case step.Gate != nil:
		r.gate(ctx, step, entry)
		return false
	case step.Trigger != nil:
		return r.trigger(ctx, step, entry)
	}
	return r.command(ctx, index, step, entry)
}

func (r *stepsRun) noteBase() {
	r.base, r.baseErr = noteBase(r.workspace, r.request.BaseBranch, r.request.Repository)
}

func (r *stepsRun) restore(ctx context.Context) bool {
	if r.restored {
		return true
	}
	if err := restoreCheckpoint(ctx, r.workspace, r.request.Checkpoint, r.request.Repository, r.log); err != nil {
		r.output.State = StateFailed
		r.output.FailedStep = r.request.ResumeFromStep
		r.output.Error = fmt.Sprintf("restore checkpoint: %v", err)
		return false
	}
	r.restored = true
	// The gate of the earlier run already checked what this change builds on.
	if checkpoint := r.request.Checkpoint; r.base != nil && checkpoint != nil && checkpoint.HeadSHA != "" {
		change := contract.ReadCheckpoint(checkpoint)
		if outside, err := builtOn(change, checkpoint); err == nil {
			r.base.commits = append(r.base.commits, outside...)
		}
		r.allowed = checkpoint.AllowedSecrets
		if r.request.PushAllowedBy != "" {
			r.allowed = allowedSecrets(checkpoint, r.workspace.namedSecrets(r.secrets), r.request.PushAllowed)
		}
	}
	r.reviews.restored()
	return true
}

// stop ends the run at a step. It returns false, so a step can return it.
func (r *stepsRun) stop(step runnerv1.Step, entry *runnerv1.StageResult, state, reason string) bool {
	entry.State, entry.Error = state, reason
	r.output.State = state
	r.output.FailedStep = step.Name
	r.output.Error = fmt.Sprintf("step %s: %s", step.Name, reason)
	return false
}

func (r *stepsRun) gate(ctx context.Context, step runnerv1.Step, entry *runnerv1.StageResult) {
	if errors.Is(ctx.Err(), context.Canceled) {
		r.stop(step, entry, StateCancelled, "run cancelled")
		return
	}
	_ = r.log.stepStarted(step.Name)
	var details string
	var extraFiles []string
	if name := step.Gate.Details; name != "" {
		if !runnerv1.ValidControlFileName(name) {
			r.stop(step, entry, StateFailed, fmt.Sprintf("invalid gate details filename %q", name))
			return
		}
		var err error
		if details, err = readControlFile(r.workspace.Control, name); err != nil {
			r.stop(step, entry, StateFailed, fmt.Sprintf("read gate details %s: %v", name, err))
			return
		}
		extraFiles = append(extraFiles, name)
	}
	checkpoint, err := r.checkpoint(step, false, extraFiles...)
	switch {
	case errors.Is(err, errCheckpointTooLarge):
		r.stop(step, entry, StateFailed, fmt.Sprintf("cannot pause at gate %s: the change is over the %d MiB limit: %v", step.Name, runnerv1.MaxPatchBytes>>20, err))
	case err != nil:
		r.stop(step, entry, StateFailed, fmt.Sprintf("cannot pause at gate %s: capture workspace checkpoint: %v", step.Name, err))
	default:
		entry.State = runnerv1.StageWaiting
		r.output.State = StateWaiting
		r.output.GateStep = step.Name
		r.output.GateDetails = details
		r.output.Checkpoint = checkpoint
	}
}

func (r *stepsRun) checkpoint(step runnerv1.Step, held bool, extraFiles ...string) (*runnerv1.Checkpoint, error) {
	if r.baseErr != nil {
		return nil, fmt.Errorf("note where the job starts: %w", r.baseErr)
	}
	extraFiles = append(extraFiles, linkedJobFiles(r.request.Steps)...)
	checkpoint, err := saveCheckpoint(r.workspace, r.base, step.Name, extraFiles...)
	if err != nil {
		return nil, err
	}
	checkpoint.AllowedSecrets = r.allowed
	return withoutSecrets(checkpoint, r.workspace.namedSecrets(r.secrets), held)
}

func (r *stepsRun) trigger(ctx context.Context, step runnerv1.Step, entry *runnerv1.StageResult) bool {
	if errors.Is(ctx.Err(), context.Canceled) {
		return r.stop(step, entry, StateCancelled, "run cancelled")
	}
	entry.StartedAt = time.Now().UTC()
	_ = r.log.stepStarted(step.Name)
	asked, intent, err := triggerRequest(r.workspace.Control, step)
	if err != nil {
		return r.stop(step, entry, StateFailed, err.Error())
	}
	_ = r.log.appendOutput("stdout", []byte(intent+"\n"))
	_ = r.log.append("step.trigger", "", intent)
	r.output.Triggers = append(r.output.Triggers, asked)
	entry.State = StateSucceeded
	return true
}

func triggerRequest(control string, step runnerv1.Step) (runnerv1.TriggerRequest, string, error) {
	if step.Trigger.From != "" {
		asked, err := linkedJobs(control, step)
		if err != nil {
			return runnerv1.TriggerRequest{}, "", err
		}
		return asked, linkedIntent(step.Trigger.From, asked.Jobs), nil
	}
	asked := runnerv1.TriggerRequest{Step: step.Name, Pipeline: step.Trigger.Pipeline}
	intent := fmt.Sprintf("Trigger pipeline %s", step.Trigger.Pipeline)
	if len(step.Trigger.Vars) > 0 {
		asked.Vars = maps.Clone(step.Trigger.Vars)
		parts := make([]string, 0, len(asked.Vars))
		for _, name := range slices.Sorted(maps.Keys(asked.Vars)) {
			parts = append(parts, fmt.Sprintf("%s=%s", name, asked.Vars[name]))
		}
		intent += " (" + strings.Join(parts, ", ") + ")"
	}
	return asked, intent, nil
}

type endedCommand struct {
	Result
	err           error
	lastLine      string
	limit         *runnerv1.UsageLimit
	summaryBefore string
}

func (r *stepsRun) command(ctx context.Context, index int, step runnerv1.Step, entry *runnerv1.StageResult) bool {
	control := r.workspace.Control
	var ended endedCommand
	ended.summaryBefore, _ = readControlFile(control, contract.ResultFile)
	// Only the step that fails says whether its push was held, or when
	// to try again.
	removeControlFile(control, contract.PushHeldFile)
	removeControlFile(control, contract.RetryAtFile)
	entry.StartedAt = time.Now().UTC()
	stderr := &lastLine{}
	_, merges := contract.ParseMergeStep(step.Run)
	if r.workspace.RefreshToken != nil {
		ended.err = r.workspace.RefreshToken(ctx)
	}
	var shipped *runnerv1.Ship
	if ended.err == nil || ctx.Err() != nil {
		ended.Result, shipped, ended.err = runStep(ctx, r.request, step, r.spend.left(step), merges, r.workspace, r.dataDirectory, r.log, time.Until(r.deadline), stderr)
	}
	if ended.State == "" {
		ended.State = StateFailed
	}
	r.workspace.protectClones(r.request.Read, r.request.Siblings)
	entry.State = ended.State
	entry.DurationMillis = ended.DurationMillis
	ended.limit = stepUsage(control, entry)
	r.reviews.stepEnded(step.Name)
	if over := r.spend.add(step, entry); over != nil && (ended.State == StateSucceeded || ended.State == StateFailed) {
		ended.State, entry.State = StateFailed, StateFailed
		ended.err = errors.New(overBudgetError(*over))
		r.output.OverBudget = over
	}
	if ended.State != StateSucceeded {
		ended.lastLine = stderr.String()
		r.commandFailed(index, step, entry, ended)
		return false
	}
	if merges {
		r.handedOver = shipped
	}
	if step.Name == "checkout" {
		r.noteBase()
	}
	if index == r.checkoutIndex && index < r.resumeIndex && !r.restore(ctx) {
		return false
	}
	if r.request.FailedCheck != "" {
		if cause := r.causes.after(control, r.log); cause != nil {
			r.output.CheckCause = cause
			r.output.Report = &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: causeSummary(r.request.FailedCheck, *cause)}
			return false
		}
	}
	return true
}

func (r *stepsRun) commandFailed(index int, step runnerv1.Step, entry *runnerv1.StageResult, ended endedCommand) {
	control := r.workspace.Control
	r.output.State = ended.State
	r.output.FailedStep = step.Name
	if ended.err != nil {
		entry.Error = ended.err.Error()
	}
	if ended.lastLine != "" && ended.State == StateFailed {
		entry.Error = strings.TrimPrefix(entry.Error+": "+ended.lastLine, ": ")
	}
	if ended.State == StateFailed {
		r.output.PushHeld = heldPush(control)
		r.output.UsageLimit = usageLimit(control, ended.ExitCode, ended.limit, time.Now())
	}
	if ended.State == StateFailed || ended.State == StateTimedOut {
		if summary, err := readControlFile(control, contract.ResultFile); err == nil && summary != "" && summary != ended.summaryBefore {
			r.output.Report = &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: summary, FailedStep: step.Name}
		}
		// A merge gate run starts over at its head, so it keeps nothing to resume from.
		if r.request.HeadSHA == "" && canCheckpointStep(r.request.Steps, index) {
			checkpoint, err := r.checkpoint(step, r.output.PushHeld != nil)
			if err != nil {
				entry.Error = strings.TrimPrefix(entry.Error+"; no checkpoint saved, so this run cannot resume: "+err.Error(), "; ")
			}
			r.output.Checkpoint = checkpoint
		}
	}
	r.output.Error = fmt.Sprintf("step %s: %s", step.Name, entry.Error)
}

func (r *stepsRun) finish() runnerv1.Completion {
	output := &r.output
	if output.State == StateSucceeded && output.Report == nil {
		var err error
		if output.Report, err = finalReport(r.workspace.Control); err != nil {
			output.State, output.Error = StateFailed, err.Error()
		}
	}
	if err := r.log.close(); err != nil && output.Error == "" {
		output.Error = err.Error()
	}
	output.Tokens, output.Cost = totals(output.Stages)
	output.Patch = savedPatch(r.workspace.Control)
	output.Change = captureChange(r.workspace, r.request.BaseBranch, r.request.BaseSHA)
	output.Route = runRoute(r.workspace.Control)
	output.Holdout = runHoldout(r.workspace.Control)
	if output.State == StateSucceeded {
		output.Ship = r.handedOver
	}
	secrets := slices.Concat(r.secrets, r.workspace.secretValues())
	output.Reviews = r.reviews.report(secrets)
	maskResult(output, secrets)
	return *output
}
