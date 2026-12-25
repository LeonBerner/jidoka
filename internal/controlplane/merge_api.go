package controlplane

import (
	"context"
	"log/slog"
	"strings"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/apicall"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func (a jobAPI) MergePullRequest(ctx context.Context, request *connect.Request[jidokav1.MergePullRequestRequest]) (*connect.Response[jidokav1.MergePullRequestResponse], error) {
	s := a.server
	caller, _ := apicall.CallerFrom(ctx)
	id := request.Msg.GetJobId()
	actsFor, err := s.callers.ActsFor(ctx)
	if err != nil {
		return nil, apicall.Error(err)
	}
	record, err := s.merge.Merge(ctx, id, caller.Name, actsFor)
	if err != nil {
		return nil, apicall.LookupError("job", id, err)
	}
	s.auditLog.Succeeded(ctx, request, "job.merged", record.ID, slog.Int("pull_request", record.PRNumber))
	job, err := s.jobFor(ctx, record)
	if err != nil {
		return nil, apicall.Error(err)
	}
	return connect.NewResponse(&jidokav1.MergePullRequestResponse{Job: job}), nil
}

func holdOf(job jobstore.Job, entries []jobstore.Entry) string {
	if job.State != jobs.PRReady || engine.WaitsForChecks(job) {
		return ""
	}
	for i := len(entries) - 1; i >= 0; i-- {
		switch entries[i].Kind {
		case jobstore.EntryMessage:
			return entries[i].Body
		case jobstore.EntryReport:
			if _, summary, found := strings.Cut(entries[i].Body, ": "); found {
				return summary
			}
			return entries[i].Body
		}
	}
	return ""
}
