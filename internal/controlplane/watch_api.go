package controlplane

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
)

// WatchJobs is not served yet.
func (a jobAPI) WatchJobs(context.Context, *connect.Request[jidokav1.WatchJobsRequest], *connect.ServerStream[jidokav1.WatchJobsResponse]) error {
	return connect.NewError(connect.CodeUnimplemented, errors.New("WatchJobs is not served yet"))
}

// WatchJob is not served yet.
func (a jobAPI) WatchJob(context.Context, *connect.Request[jidokav1.WatchJobRequest], *connect.ServerStream[jidokav1.WatchJobResponse]) error {
	return connect.NewError(connect.CodeUnimplemented, errors.New("WatchJob is not served yet"))
}
