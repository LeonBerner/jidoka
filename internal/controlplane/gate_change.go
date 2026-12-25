package controlplane

import (
	"context"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func (a jobAPI) GetGateChange(ctx context.Context, request *connect.Request[jidokav1.GetGateChangeRequest]) (*connect.Response[jidokav1.GetGateChangeResponse], error) {
	record, err := a.callers.ReadableJob(ctx, request.Msg.GetJobId())
	if err != nil {
		return nil, err
	}
	run, change, err := a.actions.GateChange(ctx, record)
	if err != nil {
		return nil, apicall.Error(err)
	}
	response := &jidokav1.GetGateChangeResponse{RunId: run, Uncommitted: fileChangeMessages(change.Uncommitted)}
	for _, commit := range change.Commits {
		response.Commits = append(response.Commits, &jidokav1.CommitChange{Sha: commit.SHA, Subject: strings.ToValidUTF8(commit.Subject, "\uFFFD"), Files: fileChangeMessages(commit.Files)})
	}
	return connect.NewResponse(response), nil
}

var fileChangeKinds = map[contract.FileChangeKind]jidokav1.FileChangeKind{
	contract.FileModified: jidokav1.FileChangeKind_FILE_CHANGE_KIND_MODIFIED,
	contract.FileAdded:    jidokav1.FileChangeKind_FILE_CHANGE_KIND_ADDED,
	contract.FileDeleted:  jidokav1.FileChangeKind_FILE_CHANGE_KIND_DELETED,
	contract.FileRenamed:  jidokav1.FileChangeKind_FILE_CHANGE_KIND_RENAMED,
}

// A diff can hold any bytes, and the API sends text.
func fileChangeMessages(files []contract.FileChange) []*jidokav1.FileChange {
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
	back := engine.SendBack{Message: request.Msg.GetMessage(), Run: request.Msg.GetRunId()}
	for _, comment := range request.Msg.GetComments() {
		back.Comments = append(back.Comments, jobs.LineComment{Commit: comment.GetCommit(), Path: comment.GetPath(), Line: int(comment.GetLine()), Old: comment.GetSide() == jidokav1.DiffSide_DIFF_SIDE_OLD, Body: comment.GetBody()})
	}
	job, err := a.jobAction(ctx, request, "gate.sent_back", request.Msg.GetJobId(), func(by string, actsFor jobs.ActsFor) (jobstore.Job, error) {
		return a.actions.SendBack(ctx, request.Msg.GetJobId(), by, actsFor, back)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&jidokav1.SendBackGateResponse{Job: job}), nil
}
