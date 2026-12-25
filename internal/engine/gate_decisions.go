package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
	"github.com/LeonBerner/jidoka/internal/platform/mask"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

const (
	maxGateReasonBytes  = 1024
	maxSendBackComments = 50
	// maxSendBackBytes keeps the log entry whole in the prompt, where
	// jobstore.RenderLog cuts an entry that does not fit.
	maxSendBackBytes = 24 << 10
	maxQuotedLine    = 400
)

var ErrGateUnresumable = errors.New("gate cannot be resumed")

func gateReason(reason string) string {
	reason = strings.TrimSpace(strings.ToValidUTF8(strings.TrimSpace(reason), ""))
	reason = strings.ReplaceAll(reason, "\x00", "")
	return strings.TrimSpace(strings.ToValidUTF8(reason[:min(len(reason), maxGateReasonBytes)], ""))
}

func (p PersonActions) Approve(ctx context.Context, id, by string, actsFor jobs.ActsFor, reason string) (jobstore.Job, error) {
	job, err := p.Access.Writable(ctx, id, actsFor, "approve a gate")
	if err != nil {
		return jobstore.Job{}, err
	}
	next, err := p.stepAfterGate(job)
	if err != nil {
		return jobstore.Job{}, err
	}
	return p.Signals.Signal(ctx, id, orchestrator.ApproveGate{By: by, ActsFor: actsFor, Reason: gateReason(reason), NextStep: next})
}

func (p PersonActions) stepAfterGate(job jobstore.Job) (string, error) {
	if job.State != jobs.Waiting {
		return "", jobs.ErrNotWaiting
	}
	unresumable := func(format string, args ...any) (string, error) {
		return "", fmt.Errorf("%w: %s", ErrGateUnresumable, fmt.Sprintf(format, args...))
	}
	if job.Gate == nil || job.Gate.Step == "" {
		return unresumable("job %q has no active gate step", job.ID)
	}
	step := job.Gate.Step
	pipeline, ok := p.Factory().Pipeline(job.Agent)
	if !ok {
		return unresumable("pipeline %q is no longer in the factory; cancel this job instead", job.Agent)
	}
	gate := pipelineStepIndex(pipeline.Steps, step)
	switch {
	case gate < 0:
		return unresumable("gate step %q is no longer in pipeline %q; cancel this job instead", step, job.Agent)
	case pipeline.Steps[gate].Gate == nil:
		return unresumable("step %q in pipeline %q is no longer a gate; cancel this job instead", step, job.Agent)
	case gate+1 >= len(pipeline.Steps):
		return unresumable("gate step %q has no following step in pipeline %q; cancel this job instead", step, job.Agent)
	}
	return pipeline.Steps[gate+1].Name, nil
}

func (p PersonActions) Deny(ctx context.Context, id, by string, actsFor jobs.ActsFor, reason string) (jobstore.Job, error) {
	if _, err := p.Access.Writable(ctx, id, actsFor, "deny a gate"); err != nil {
		return jobstore.Job{}, err
	}
	return p.Signals.Signal(ctx, id, orchestrator.DenyGate{By: by, ActsFor: actsFor, Reason: gateReason(reason)})
}

// GateChange is the change that a gate shows, and the run that made it.
func (p PersonActions) GateChange(ctx context.Context, job jobstore.Job) (string, contract.Change, error) {
	if job.State != jobs.Waiting {
		return "", contract.Change{}, jobs.ErrNotWaiting
	}
	run, checkpoint, err := p.Jobs.LatestCheckpoint(ctx, job.ID)
	if errors.Is(err, jobs.ErrNoCheckpoint) {
		return "", contract.Change{}, &RefusedError{Because: StateForbids, err: err}
	}
	if err != nil {
		return "", contract.Change{}, err
	}
	return run, contract.ReadChange(string(checkpoint.Patch), string(checkpoint.Worktree)), nil
}

func (p PersonActions) GateTriggers(ctx context.Context, job jobstore.Job) ([]GateTrigger, error) {
	if job.State != jobs.Waiting {
		return nil, nil
	}
	pipeline, ok := p.Factory().Pipeline(job.Agent)
	if !ok {
		return nil, nil
	}
	_, checkpoint, err := p.Jobs.LatestCheckpoint(ctx, job.ID)
	if errors.Is(err, jobs.ErrNoCheckpoint) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return GateTriggers(pipeline.WithAgentOptions(job.AgentOptions), checkpoint), nil
}

// SendBackStep is empty when the gate cannot send the job back.
func (p PersonActions) SendBackStep(job jobstore.Job) string {
	if job.State != jobs.Waiting || job.Gate == nil {
		return ""
	}
	pipeline, _ := p.Factory().Pipeline(job.Agent)
	return pipeline.SendBackTo[job.Gate.Step]
}

type SendBack struct {
	Message string
	// Run is the run whose change the person read.
	Run      string
	Comments []jobs.LineComment
}

func (p PersonActions) SendBack(ctx context.Context, id, by string, actsFor jobs.ActsFor, back SendBack) (jobstore.Job, error) {
	invalid := func(format string, args ...any) (jobstore.Job, error) {
		return jobstore.Job{}, refused(AskInvalid, format, args...)
	}
	job, err := p.Access.Writable(ctx, id, actsFor, "send a job back from a gate")
	if err != nil {
		return jobstore.Job{}, err
	}
	message := strings.TrimSpace(back.Message)
	switch {
	case message == "" && len(back.Comments) == 0:
		return invalid("say what to change, in a message or in a comment on a line")
	case len(message) > maxMessageBytes:
		return invalid("a message is at most %d bytes, and this one is %d", maxMessageBytes, len(message))
	case len(back.Comments) > maxSendBackComments:
		return invalid("send at most %d comments at once, not %d", maxSendBackComments, len(back.Comments))
	case len(back.Comments) > 0 && back.Run == "":
		return invalid("comments need the run_id of the change that they are about")
	}
	run, change, err := p.GateChange(ctx, job)
	if err != nil {
		return jobstore.Job{}, err
	}
	toStep := p.SendBackStep(job)
	if toStep == "" {
		return jobstore.Job{}, fmt.Errorf("%w: pipeline %q has no step to send the job back to; set send_back_to on its gate, or deny the gate", ErrGateUnresumable, job.Agent)
	}
	if back.Run != "" && back.Run != run {
		return jobstore.Job{}, errChangeRead
	}
	signal := orchestrator.SendBackGate{By: by, ActsFor: actsFor, Message: message, ToStep: toStep, CheckpointRun: run}
	for _, comment := range back.Comments {
		quoted, err := quoteLine(change, comment)
		if err != nil {
			return invalid("%w", err)
		}
		signal.Comments = append(signal.Comments, quoted)
	}
	if size := len(jobs.GateSentBack{Message: message, ToStep: toStep, Comments: signal.Comments}.Text(job.Gate.Step)); size > maxSendBackBytes {
		return invalid("the message and the comments are at most %d bytes with the lines that they quote, and these are %d", maxSendBackBytes, size)
	}
	sent, err := p.Signals.Signal(ctx, job.ID, signal)
	if errors.Is(err, jobs.ErrStale) {
		return jobstore.Job{}, errChangeRead
	}
	return sent, err
}

var errChangeRead = refused(StateForbids, "the job ran again since you read its change; read the change again")

func quoteLine(change contract.Change, about jobs.LineComment) (jobs.LineComment, error) {
	about.Body = strings.TrimSpace(about.Body)
	switch {
	case about.Body == "":
		return about, fmt.Errorf("the comment on %s line %d is empty", about.Path, about.Line)
	case len(about.Body) > maxMessageBytes:
		return about, fmt.Errorf("the comment on %s line %d is over %d bytes", about.Path, about.Line, maxMessageBytes)
	}
	files := change.Uncommitted
	if about.Commit != "" {
		at := slices.IndexFunc(change.Commits, func(commit contract.CommitChange) bool { return commit.SHA == about.Commit })
		if at < 0 {
			return about, fmt.Errorf("the change has no commit %q", about.Commit)
		}
		files = change.Commits[at].Files
	}
	for _, file := range files {
		if strings.ToValidUTF8(file.Path, "\uFFFD") != about.Path {
			continue
		}
		if line, ok := file.Line(about.Line, about.Old); ok {
			about.Code = mask.Quote(strings.ToValidUTF8(line, "\uFFFD"), maxQuotedLine)
			return about, nil
		}
	}
	return about, fmt.Errorf("the change does not show line %d of %q on that side", about.Line, about.Path)
}
