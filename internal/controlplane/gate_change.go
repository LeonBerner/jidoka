package controlplane

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/orchestrator"
	"github.com/LeonBerner/jidoka/internal/ship"
)

const (
	maxSendBackComments = 50
	// maxSendBackBytes keeps the log entry whole in the prompt, where
	// jobstore.RenderLog cuts an entry that does not fit.
	maxSendBackBytes = 24 << 10
	maxQuotedLine    = 400
)

func (s *Server) gateChange(ctx context.Context, record jobstore.Job) (string, ship.Change, error) {
	if record.State != jobs.Waiting {
		return "", ship.Change{}, jobs.ErrNotWaiting
	}
	run, checkpoint, err := s.store.LatestCheckpoint(ctx, record.ID)
	if errors.Is(err, jobs.ErrNoCheckpoint) {
		return "", ship.Change{}, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	if err != nil {
		return "", ship.Change{}, err
	}
	return run, ship.ReadChange(string(checkpoint.Patch), string(checkpoint.Worktree)), nil
}

// sendBackStep is empty when the gate cannot send the job back.
func (s *Server) sendBackStep(record jobstore.Job) string {
	loaded := s.state().live.Factory
	if loaded == nil || record.State != jobs.Waiting || record.Gate == nil {
		return ""
	}
	pipeline, _ := loaded.Pipeline(record.Agent)
	return pipeline.SendBackTo[record.Gate.Step]
}

func (a jobAPI) GetGateChange(ctx context.Context, request *connect.Request[jidokav1.GetGateChangeRequest]) (*connect.Response[jidokav1.GetGateChangeResponse], error) {
	record, err := a.server.callers.ReadableJob(ctx, request.Msg.GetJobId())
	if err != nil {
		return nil, err
	}
	run, change, err := a.server.gateChange(ctx, record)
	if err != nil {
		return nil, apicall.Error(err)
	}
	response := &jidokav1.GetGateChangeResponse{RunId: run, Uncommitted: fileChangeMessages(change.Uncommitted)}
	for _, commit := range change.Commits {
		response.Commits = append(response.Commits, &jidokav1.CommitChange{Sha: commit.SHA, Subject: strings.ToValidUTF8(commit.Subject, "\uFFFD"), Files: fileChangeMessages(commit.Files)})
	}
	return connect.NewResponse(response), nil
}

var fileChangeKinds = map[ship.FileChangeKind]jidokav1.FileChangeKind{
	ship.FileModified: jidokav1.FileChangeKind_FILE_CHANGE_KIND_MODIFIED,
	ship.FileAdded:    jidokav1.FileChangeKind_FILE_CHANGE_KIND_ADDED,
	ship.FileDeleted:  jidokav1.FileChangeKind_FILE_CHANGE_KIND_DELETED,
	ship.FileRenamed:  jidokav1.FileChangeKind_FILE_CHANGE_KIND_RENAMED,
}

// A diff can hold any bytes, and the API sends text.
func fileChangeMessages(files []ship.FileChange) []*jidokav1.FileChange {
	messages := make([]*jidokav1.FileChange, 0, len(files))
	for _, file := range files {
		message := &jidokav1.FileChange{Path: strings.ToValidUTF8(file.Path, "\uFFFD"), OldPath: strings.ToValidUTF8(file.OldPath, "\uFFFD"), Kind: fileChangeKinds[file.Kind], Binary: file.Binary}
		for _, hunk := range file.Hunks {
			lines := make([]string, len(hunk.Lines))
			for i, line := range hunk.Lines {
				lines[i] = strings.ToValidUTF8(line, "\uFFFD")
			}
			message.Hunks = append(message.Hunks, &jidokav1.DiffHunk{OldStart: int32(hunk.OldStart), NewStart: int32(hunk.NewStart), Lines: lines})
		}
		messages = append(messages, message)
	}
	return messages
}

func (a jobAPI) SendBackGate(ctx context.Context, request *connect.Request[jidokav1.SendBackGateRequest]) (*connect.Response[jidokav1.SendBackGateResponse], error) {
	job, err := a.jobAction(ctx, request, "gate.sent_back", request.Msg.GetJobId(), func(by string, actsFor jobs.ActsFor) (jobstore.Job, error) {
		return a.server.sendBackGate(ctx, request.Msg, by, actsFor)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jidokav1.SendBackGateResponse{Job: job}), nil
}

func (s *Server) sendBackGate(ctx context.Context, request *jidokav1.SendBackGateRequest, by string, actsFor jobs.ActsFor) (jobstore.Job, error) {
	invalid := func(format string, args ...any) (jobstore.Job, error) {
		return jobstore.Job{}, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf(format, args...))
	}
	existing, err := s.callers.WritableJob(ctx, request.GetJobId(), actsFor, "send a job back from a gate")
	if err != nil {
		return jobstore.Job{}, err
	}
	message, comments := strings.TrimSpace(request.GetMessage()), request.GetComments()
	switch {
	case message == "" && len(comments) == 0:
		return invalid("say what to change, in a message or in a comment on a line")
	case len(message) > maxReplyBytes:
		return invalid("a message is at most %d bytes, and this one is %d", maxReplyBytes, len(message))
	case len(comments) > maxSendBackComments:
		return invalid("send at most %d comments at once, not %d", maxSendBackComments, len(comments))
	case len(comments) > 0 && request.GetRunId() == "":
		return invalid("comments need the run_id of the change that they are about")
	}
	run, change, err := s.gateChange(ctx, existing)
	if err != nil {
		return jobstore.Job{}, err
	}
	toStep := s.sendBackStep(existing)
	if toStep == "" {
		return jobstore.Job{}, fmt.Errorf("%w: pipeline %q has no step to send the job back to; set send_back_to on its gate, or deny the gate", engine.ErrGateUnresumable, existing.Agent)
	}
	if request.GetRunId() != "" && request.GetRunId() != run {
		return jobstore.Job{}, errChangeRead
	}
	signal := orchestrator.SendBackGate{By: by, ActsFor: actsFor, Message: message, ToStep: toStep, CheckpointRun: run}
	for _, comment := range comments {
		about, err := lineComment(change, comment)
		if err != nil {
			return invalid("%w", err)
		}
		signal.Comments = append(signal.Comments, about)
	}
	if size := len(jobs.GateSentBack{Message: message, ToStep: toStep, Comments: signal.Comments}.Text(existing.Gate.Step)); size > maxSendBackBytes {
		return invalid("the message and the comments are at most %d bytes with the lines that they quote, and these are %d", maxSendBackBytes, size)
	}
	job, err := s.orchestrator.Signal(ctx, existing.ID, signal)
	if errors.Is(err, jobs.ErrStale) {
		return jobstore.Job{}, errChangeRead
	}
	return job, err
}

var errChangeRead = connect.NewError(connect.CodeFailedPrecondition, errors.New("the job ran again since you read its change; read the change again"))

func lineComment(change ship.Change, comment *jidokav1.LineComment) (jobs.LineComment, error) {
	body := strings.TrimSpace(comment.GetBody())
	about := jobs.LineComment{Commit: comment.GetCommit(), Path: comment.GetPath(), Line: int(comment.GetLine()), Old: comment.GetSide() == jidokav1.DiffSide_DIFF_SIDE_OLD, Body: body}
	switch {
	case body == "":
		return about, fmt.Errorf("the comment on %s line %d is empty", about.Path, about.Line)
	case len(body) > maxReplyBytes:
		return about, fmt.Errorf("the comment on %s line %d is over %d bytes", about.Path, about.Line, maxReplyBytes)
	}
	files := change.Uncommitted
	if about.Commit != "" {
		at := slices.IndexFunc(change.Commits, func(commit ship.CommitChange) bool { return commit.SHA == about.Commit })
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
			about.Code = runnerv1.Quote(strings.ToValidUTF8(line, "\uFFFD"), maxQuotedLine)
			return about, nil
		}
	}
	return about, fmt.Errorf("the change does not show line %d of %q on that side", about.Line, about.Path)
}
