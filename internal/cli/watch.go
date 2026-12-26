package cli

import (
	"context"
	"errors"

	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/jobclient"
)

func watchJobs(ctx context.Context, options *commandOptions, server serverFlags, needs int32) *jobclient.Watch[jobclient.JobsUpdate] {
	return jobclient.WatchJobs(ctx, dialStreams(options, server, needs), endsWatch)
}

func watchJob(ctx context.Context, options *commandOptions, server serverFlags, needs int32, jobID string, since *int64) *jobclient.Watch[jobclient.JobUpdate] {
	return jobclient.WatchJob(ctx, dialStreams(options, server, needs), jobID, since, endsWatch)
}

func dialStreams(options *commandOptions, server serverFlags, needs int32) jobclient.Dial {
	return func(ctx context.Context) (jobclient.Streams, error) {
		plane, err := dialControlPlane(ctx, options, server, needs)
		if err != nil {
			return nil, err
		}
		return newClient(plane, 0, tsunev1connect.NewJobServiceClient), nil
	}
}

// endsWatch lets a page in place of the server pass after a connection worked, because the address was right.
func endsWatch(err error, worked bool) bool {
	known, ok := errors.AsType[*failure](err)
	if !ok || known.kind == failed || worked && known.noPlane {
		return false
	}
	_, passes := canWorkLater(err)
	return !passes
}
