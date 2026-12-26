package controlplane

import (
	"context"
	"log/slog"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/apicall"
)

func (a jobAPI) MergePullRequest(ctx context.Context, request *connect.Request[tsunev1.MergePullRequestRequest]) (*connect.Response[tsunev1.MergePullRequestResponse], error) {
	caller, _ := apicall.CallerFrom(ctx)
	id := request.Msg.GetJobId()
	actsFor, err := a.callers.ActsFor(ctx)
	if err != nil {
		return nil, apicall.Error(err)
	}
	record, err := a.merge.Merge(ctx, id, caller.Name, actsFor)
	if err != nil {
		return nil, apicall.LookupError("job", id, err)
	}
	a.auditLog.Succeeded(ctx, request, "job.merged", record.ID, slog.Int("pull_request", record.PRNumber))
	job, err := a.jobFor(ctx, record)
	if err != nil {
		return nil, apicall.Error(err)
	}
	return connect.NewResponse(&tsunev1.MergePullRequestResponse{Job: job}), nil
}
