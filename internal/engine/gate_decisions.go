package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/orchestrator"
	"github.com/LeonBerner/tsune/internal/platform/mask"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

const (
	maxGateReasonBytes  = 1024
	maxSendBackComments = 50
	// maxSendBackBytes keeps the log entry whole in the prompt, where
	// record.RenderLog cuts an entry that does not fit.
	maxSendBackBytes = 24 << 10
	maxQuotedLine    = 400
)

func gateReason(reason string) string {
	reason = strings.TrimSpace(strings.ToValidUTF8(strings.TrimSpace(reason), ""))
	reason = strings.ReplaceAll(reason, "\x00", "")
	return strings.TrimSpace(strings.ToValidUTF8(reason[:min(len(reason), maxGateReasonBytes)], ""))
}

// GateAnswer approves or denies a gate.
type GateAnswer struct {
	Reason string
	// Run is the run whose gate the person read, or empty when they named none.
	Run string
}

func (a GateAnswer) explain(err error) error {
	switch {
	case !errors.Is(err, jobs.ErrStale):
		return err
	case a.Run != "":
		return errGateRead
	default:
		return errMovedOn
	}
}

func (p PersonActions) Approve(ctx context.Context, id, by string, actsFor jobs.ActsFor, answer GateAnswer) (record.Job, error) {
	if _, err := p.Access.Writable(ctx, id, actsFor, "approve a gate"); err != nil {
		return record.Job{}, err
	}
	approved, err := p.Signals.Signal(ctx, id, orchestrator.ApproveGate{By: by, ActsFor: actsFor, Reason: gateReason(answer.Reason), ReadRun: answer.Run})
	return approved, answer.explain(err)
}

func (p PersonActions) Deny(ctx context.Context, id, by string, actsFor jobs.ActsFor, answer GateAnswer) (record.Job, error) {
	if _, err := p.Access.Writable(ctx, id, actsFor, "deny a gate"); err != nil {
		return record.Job{}, err
	}
	denied, err := p.Signals.Signal(ctx, id, orchestrator.DenyGate{By: by, ActsFor: actsFor, Reason: gateReason(answer.Reason), ReadRun: answer.Run})
	return denied, answer.explain(err)
}

// GateChange is what a gate shows, and the run that made it.
type GateChange struct {
	Run string
	contract.Change
	// Start is nil when the work starts at the tip of its base branch.
	Start *runnerv1.WorkStart
	// NoRepository means that the workspace has no Git repository, so the change is unknown.
	NoRepository bool
}

func (p PersonActions) GateChange(ctx context.Context, job record.Job) (GateChange, error) {
	if job.State != jobs.Waiting {
		return GateChange{}, jobs.ErrNotWaiting
	}
	run, checkpoint, err := p.Jobs.LatestCheckpoint(ctx, job.ID)
	if errors.Is(err, jobs.ErrNoCheckpoint) {
		return GateChange{}, &RefusedError{Because: StateForbids, err: jobs.ErrNoGateChange}
	}
	if err != nil {
		return GateChange{}, err
	}
	return GateChange{Run: run, Change: contract.ReadCheckpoint(checkpoint), Start: checkpoint.Start, NoRepository: checkpoint.HeadSHA == ""}, nil
}

func (p PersonActions) GateTriggers(ctx context.Context, job record.Job) ([]GateTrigger, error) {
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
func (p PersonActions) SendBackStep(job record.Job) string {
	return sendBackStep(p.Factory(), job)
}

type SendBack struct {
	Message string
	// Run is the run whose change the person read.
	Run      string
	Comments []jobs.LineComment
}

func (p PersonActions) SendBack(ctx context.Context, id, by string, actsFor jobs.ActsFor, back SendBack) (record.Job, error) {
	invalid := func(format string, args ...any) (record.Job, error) {
		return record.Job{}, refused(AskInvalid, format, args...)
	}
	job, err := p.Access.Writable(ctx, id, actsFor, "send a job back from a gate")
	if err != nil {
		return record.Job{}, err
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
	change, err := p.GateChange(ctx, job)
	if err != nil {
		return record.Job{}, err
	}
	toStep := p.SendBackStep(job)
	if toStep == "" {
		return record.Job{}, errNoSendBack(job)
	}
	if back.Run != "" && back.Run != change.Run {
		return record.Job{}, errChangeRead
	}
	signal := orchestrator.SendBackGate{By: by, ActsFor: actsFor, Message: message, CheckpointRun: change.Run}
	for _, comment := range back.Comments {
		quoted, err := quoteLine(change.Change, comment)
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
		return record.Job{}, errChangeRead
	}
	return sent, err
}

var (
	errChangeRead = refused(StateForbids, "the job ran again since you read its change; read the change again")
	errGateRead   = refused(StateForbids, "the job ran again since you read this gate; read the gate again")
	errMovedOn    = refused(StateForbids, "the job moved on while Tsune handled your request; read the job again")
)

// commentedFiles never guesses the parent, because each has line numbers of its own.
func commentedFiles(commit contract.CommitChange, parent string) ([]contract.FileChange, error) {
	if len(commit.Parents) == 0 && parent == "" {
		return commit.Files, nil
	}
	at := slices.IndexFunc(commit.Parents, func(against contract.ParentChange) bool { return against.SHA == parent })
	switch {
	case at >= 0:
		return commit.Parents[at].Files, nil
	case parent == "":
		return nil, fmt.Errorf("commit %s is a merge, so a comment names the parent whose change it is about", commit.SHA)
	}
	return nil, fmt.Errorf("the change does not show commit %s against a parent %q", commit.SHA, parent)
}

func quoteLine(change contract.Change, about jobs.LineComment) (jobs.LineComment, error) {
	about.Body = strings.TrimSpace(about.Body)
	switch {
	case about.Body == "":
		return about, fmt.Errorf("the comment on %s line %d is empty", about.Path, about.Line)
	case len(about.Body) > maxMessageBytes:
		return about, fmt.Errorf("the comment on %s line %d is over %d bytes", about.Path, about.Line, maxMessageBytes)
	}
	files := change.Uncommitted
	if about.Commit == "" && about.Parent != "" {
		return about, fmt.Errorf("a comment that names the parent %q needs its commit too", about.Parent)
	}
	if about.Commit != "" {
		at := slices.IndexFunc(change.Commits, func(commit contract.CommitChange) bool { return commit.SHA == about.Commit })
		if at < 0 {
			return about, fmt.Errorf("the change has no commit %q", about.Commit)
		}
		var err error
		if files, err = commentedFiles(change.Commits[at], about.Parent); err != nil {
			return about, err
		}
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
