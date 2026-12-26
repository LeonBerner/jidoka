package cli

import (
	"context"
	"errors"

	"github.com/LeonBerner/tsune/internal/jobclient"
)

func watchJobs(ctx context.Context, options *commandOptions, server serverFlags, needs int32) *jobclient.Watch[jobclient.JobsUpdate] {
	return jobclient.WatchJobs(ctx, nil, nil)
}

func watchJob(ctx context.Context, options *commandOptions, server serverFlags, needs int32, jobID string, since *int64) *jobclient.Watch[jobclient.JobUpdate] {
	return jobclient.WatchJob(ctx, nil, jobID, since, nil)
}

type planeStream struct{}

func (planeStream) failed(error) error { return errors.New("the stream is not written yet") }
