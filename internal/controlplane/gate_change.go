package controlplane

import (
	"context"
	"strings"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/apicall"
	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

func (a jobAPI) GetGateChange(ctx context.Context, request *connect.Request[tsunev1.GetGateChangeRequest]) (*connect.Response[tsunev1.GetGateChangeResponse], error) {
	record, err := a.callers.ReadableJob(ctx, request.Msg.GetJobId())
	if err != nil {
		return nil, err
	}
	change, err := a.actions.GateChange(ctx, record)
	if err != nil {
		return nil, apicall.Error(err)
	}
	response := &tsunev1.GetGateChangeResponse{RunId: change.Run, Uncommitted: fileChangeMessages(change.Uncommitted), NoRepository: change.NoRepository}
	if start := change.Start; start != nil {
		response.Start = &tsunev1.WorkStart{BaseBranch: strings.ToValidUTF8(start.BaseBranch, "\uFFFD"), Sha: start.SHA, Behind: int32(start.Behind)}
	}
	for _, commit := range change.Commits {
		message := &tsunev1.CommitChange{Sha: commit.SHA, Subject: strings.ToValidUTF8(commit.Subject, "\uFFFD"), Files: fileChangeMessages(commit.Files)}
		for _, parent := range commit.Parents {
			message.Parents = append(message.Parents, &tsunev1.ParentChange{Sha: parent.SHA, BaseBranch: strings.ToValidUTF8(parent.BaseBranch, "\uFFFD"), Files: fileChangeMessages(parent.Files)})
		}
		response.Commits = append(response.Commits, message)
	}
	return connect.NewResponse(response), nil
}

var fileChangeKinds = map[contract.FileChangeKind]tsunev1.FileChangeKind{
	contract.FileModified: tsunev1.FileChangeKind_FILE_CHANGE_KIND_MODIFIED,
	contract.FileAdded:    tsunev1.FileChangeKind_FILE_CHANGE_KIND_ADDED,
	contract.FileDeleted:  tsunev1.FileChangeKind_FILE_CHANGE_KIND_DELETED,
	contract.FileRenamed:  tsunev1.FileChangeKind_FILE_CHANGE_KIND_RENAMED,
}

// A diff can hold any bytes, and the API sends text.
func fileChangeMessages(files []contract.FileChange) []*tsunev1.FileChange {
	messages := make([]*tsunev1.FileChange, 0, len(files))
	for _, file := range files {
		message := &tsunev1.FileChange{Path: strings.ToValidUTF8(file.Path, "\uFFFD"), OldPath: strings.ToValidUTF8(file.OldPath, "\uFFFD"), Kind: fileChangeKinds[file.Kind], Binary: file.Binary}
		for _, hunk := range file.Hunks {
			lines := make([]string, len(hunk.Lines))
			for i, line := range hunk.Lines {
				lines[i] = strings.ToValidUTF8(line, "\uFFFD")
			}
			message.Hunks = append(message.Hunks, &tsunev1.DiffHunk{OldStart: int32(hunk.OldStart), NewStart: int32(hunk.NewStart), Lines: lines})
		}
		messages = append(messages, message)
	}
	return messages
}

func (a jobAPI) SendBackGate(ctx context.Context, request *connect.Request[tsunev1.SendBackGateRequest]) (*connect.Response[tsunev1.SendBackGateResponse], error) {
	back := engine.SendBack{Message: request.Msg.GetMessage(), Run: request.Msg.GetRunId()}
	for _, comment := range request.Msg.GetComments() {
		back.Comments = append(back.Comments, jobs.LineComment{Commit: comment.GetCommit(), Parent: comment.GetParent(), Path: comment.GetPath(), Line: int(comment.GetLine()), Old: comment.GetSide() == tsunev1.DiffSide_DIFF_SIDE_OLD, Body: comment.GetBody()})
	}
	job, err := a.jobAction(ctx, request, "gate.sent_back", request.Msg.GetJobId(), func(by string, actsFor jobs.ActsFor) (record.Job, error) {
		return a.actions.SendBack(ctx, request.Msg.GetJobId(), by, actsFor, back)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&tsunev1.SendBackGateResponse{Job: job}), nil
}
