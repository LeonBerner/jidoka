package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobwords"
	"github.com/LeonBerner/tsune/internal/platform/termtext"
)

const (
	revisionWithGroups   int32 = 4
	revisionWithIDPrefix int32 = 7

	maxListedMatches = 20
	matchTitleWidth  = 36
)

const jobNameHelp = "Name the job by its ID, by the start of its ID with at least 4 characters after \"j_\", or by its branch. In a script, give the whole ID."

func newJobCommand(options *commandOptions) *cobra.Command {
	group := newGroup("job", "Start, follow and change jobs", "Start jobs on a control plane, look at them, and change them.")
	group.AddCommand(newJobStartCommand(options), newJobListCommand(options), newJobShowCommand(options), newJobLogCommand(options))
	addJobChangeCommands(group, options)
	return group
}

func groupWord(group tsunev1.JobGroup) string {
	return jobwords.Group(group)
}

func stateWord(state tsunev1.JobState) string { return jobwords.State(state) }

func oneJob(command *cobra.Command, args []string) error {
	if len(args) != 1 {
		return wrongUse(fmt.Errorf("name one job: tsune job %s <job>", command.Name()))
	}
	return nil
}

func hintFlags(options *commandOptions, server serverFlags) string {
	flags := configFlag(options.configPath)
	if server.url != "" {
		flags += " --url " + shellWord(withoutPassword(server.url))
	}
	return flags
}

type foundJob struct {
	id    string
	flags string
	plane controlPlane
	page  *tsunev1.GetJobResponse
}

func findJob(ctx context.Context, options *commandOptions, server serverFlags, name string) (foundJob, error) {
	prefix, err := jobs.IDPrefixOf(name)
	if err != nil {
		return foundJob{}, wrongUse(fmt.Errorf("%q does not name a job. Give the ID of the job, the start of the ID with at least 4 characters after \"j_\", or the branch", name))
	}
	plane, err := dialControlPlane(ctx, options, server, revisionWithIDPrefix)
	if err != nil {
		return foundJob{}, err
	}
	client := newClient(plane, operatorCallTimeout, tsunev1connect.NewJobServiceClient)
	id, flags := string(prefix), hintFlags(options, server)
	if !prefix.IsWhole() {
		if id, err = onlyMatch(ctx, client, prefix, flags); err != nil {
			return foundJob{}, err
		}
	}
	response, err := client.GetJob(ctx, connect.NewRequest(&tsunev1.GetJobRequest{JobId: id}))
	if err != nil {
		return foundJob{}, err
	}
	return foundJob{id: id, flags: flags, plane: plane, page: response.Msg}, nil
}

func onlyMatch(ctx context.Context, client tsunev1connect.JobServiceClient, prefix jobs.IDPrefix, flags string) (string, error) {
	response, err := client.ListJobs(ctx, connect.NewRequest(&tsunev1.ListJobsRequest{IdPrefix: string(prefix), Limit: maxListedMatches}))
	if err != nil {
		return "", err
	}
	matches := slices.DeleteFunc(response.Msg.Jobs, func(job *tsunev1.Job) bool {
		id, err := jobs.ParseIDPrefix(job.Id)
		return err != nil || !id.IsWhole() || !prefix.Matches(job.Id)
	})
	switch len(matches) {
	case 0:
		return "", &failure{kind: notFound, err: fmt.Errorf("found no job with an ID that starts with %s. To see the jobs, use tsune job list%s", prefix, flags)}
	case 1:
		return matches[0].Id, nil
	}
	total := max(int(response.Msg.Total), len(matches))
	var said strings.Builder
	fmt.Fprintf(&said, "%d jobs have an ID that starts with %s. Give more of the ID:", total, prefix)
	for _, job := range matches {
		fmt.Fprintf(&said, "\n  %s  %s", job.Id, termtext.Cut(matchTitleWidth, termtext.OneLine(job.Title)))
	}
	if more := total - len(matches); more > 0 {
		fmt.Fprintf(&said, "\n  and %d more", more)
	}
	return "", wrongUse(errors.New(said.String()))
}
