package cli

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/reflect/protoreflect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/jobs/record"
)

const minTitleWidth = 20

var groupOrder = []tsunev1.JobGroup{
	tsunev1.JobGroup_JOB_GROUP_NEEDS_PERSON, tsunev1.JobGroup_JOB_GROUP_FAILED,
	tsunev1.JobGroup_JOB_GROUP_WORKING, tsunev1.JobGroup_JOB_GROUP_ENDED,
}

// The board view has each job of the other groups, but only the newest of these two.
var statesOfEndedGroup = map[tsunev1.JobGroup][]tsunev1.JobState{
	tsunev1.JobGroup_JOB_GROUP_FAILED: {tsunev1.JobState_JOB_STATE_FAILED},
	tsunev1.JobGroup_JOB_GROUP_ENDED:  {tsunev1.JobState_JOB_STATE_DONE, tsunev1.JobState_JOB_STATE_CANCELLED},
}

type jobQuery struct {
	repository, source string
	groups             []tsunev1.JobGroup
	states             []tsunev1.JobState
	paged              bool
	limit, offset      int
}

func newJobListCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	var query jobQuery
	var asJSON, all bool
	var groups, states []string
	command := &cobra.Command{
		Use:   "list",
		Short: "List jobs",
		Long: "List the jobs that need a person first, then those that failed, those that Tsune works on and those that ended. " +
			"The list has each job that did not end, and only the newest 20 that failed or ended. " +
			"With --all, --state, --limit or --offset, it goes through each job in pages, newest first. " +
			"With --group, it goes through the jobs of these groups in pages.",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			var err error
			if query.groups, err = valuesOf("group", groups, groupWord); err != nil {
				return err
			}
			if query.states, err = valuesOf("state", states, stateWord); err != nil {
				return err
			}
			if query.limit < 1 || query.limit > record.MaxJobLimit {
				return wrongUse(fmt.Errorf("--limit must be from 1 to %d", record.MaxJobLimit))
			}
			if query.offset < 0 || query.offset > math.MaxInt32 {
				return wrongUse(fmt.Errorf("--offset must be from 0 to %d", math.MaxInt32))
			}
			query.paged = all || len(states) > 0 || command.Flags().Changed("limit") || command.Flags().Changed("offset")
			return runJobList(command.Context(), options, server, query, asJSON)
		},
	}
	command.Flags().StringVar(&query.repository, "repo", "", "only jobs of this repository, as owner/name")
	command.Flags().StringVar(&query.source, "source", "", "only jobs from this source, such as web, api or schedule")
	command.Flags().StringArrayVar(&groups, "group", nil, "only jobs of this group: needs-person, failed, working or ended. Can be repeated")
	command.Flags().StringArrayVar(&states, "state", nil, "only jobs in this state: queued, running, waiting, pr_ready, done, failed or cancelled. Can be repeated")
	command.Flags().BoolVar(&all, "all", false, "list each job, also each one that failed or ended")
	command.Flags().IntVar(&query.limit, "limit", 50, "the most jobs to list, from 1 to 200")
	command.Flags().IntVar(&query.offset, "offset", 0, "how many jobs to skip")
	addJSONFlag(command, &asJSON)
	server.add(command, "API token that can read")
	return command
}

func valuesOf[E protoreflect.Enum](flag string, given []string, word func(E) string) ([]E, error) {
	var zero E
	known := map[string]E{}
	var words []string
	for i := 1; i < zero.Descriptor().Values().Len(); i++ {
		value := zero.Type().New(zero.Descriptor().Values().Get(i).Number()).(E)
		known[word(value)] = value
		words = append(words, word(value))
	}
	var values []E
	for _, name := range given {
		value, ok := known[name]
		if !ok {
			return nil, wrongUse(fmt.Errorf("--%s %q is not known. Use one of these: %s", flag, name, strings.Join(words, ", ")))
		}
		values = append(values, value)
	}
	return values, nil
}

func runJobList(ctx context.Context, options *commandOptions, server serverFlags, query jobQuery, asJSON bool) error {
	plane, err := dialControlPlane(ctx, options, server, revisionWithGroups)
	if err != nil {
		return err
	}
	client := newClient(plane, operatorCallTimeout, tsunev1connect.NewJobServiceClient)
	var list *tsunev1.ListJobsResponse
	switch {
	case len(query.groups) > 0:
		list, err = pageOfGroups(ctx, client, query)
	case query.paged:
		list, err = query.page(ctx, client, query.states, query.limit, query.offset)
	default:
		if list, err = query.board(ctx, client); err == nil {
			slices.SortStableFunc(list.Jobs, func(a, b *tsunev1.Job) int { return placeOf(a.Group) - placeOf(b.Group) })
		}
	}
	if err != nil {
		return err
	}
	if err := printAnswer(options.stdout, asJSON, list, func(out io.Writer) {
		if len(list.Jobs) > 0 {
			printJobs(out, list.Jobs, terminalColumns(options.stdout, 0))
		}
	}); err != nil || asJSON {
		return err
	}
	if said := query.note(list); said != "" {
		fmt.Fprintln(options.stderr, said)
	}
	return nil
}

func placeOf(group tsunev1.JobGroup) int { return max(slices.Index(groupOrder, group), 0) }

func (q jobQuery) page(ctx context.Context, client tsunev1connect.JobServiceClient, states []tsunev1.JobState, limit, offset int) (*tsunev1.ListJobsResponse, error) {
	response, err := client.ListJobs(ctx, connect.NewRequest(&tsunev1.ListJobsRequest{
		Repository: q.repository, Source: q.source, States: states, View: tsunev1.JobListView_JOB_LIST_VIEW_LIST, Limit: int32(limit), Offset: int32(offset),
	}))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

func (q jobQuery) board(ctx context.Context, client tsunev1connect.JobServiceClient) (*tsunev1.ListJobsResponse, error) {
	response, err := client.ListJobs(ctx, connect.NewRequest(&tsunev1.ListJobsRequest{
		Repository: q.repository, Source: q.source, States: q.states, View: tsunev1.JobListView_JOB_LIST_VIEW_BOARD, DoneLimit: record.DefaultBoardDoneLimit,
	}))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

// pageOfGroups puts the groups one after the other and cuts one page out of them.
func pageOfGroups(ctx context.Context, client tsunev1connect.JobServiceClient, query jobQuery) (*tsunev1.ListJobsResponse, error) {
	answer := &tsunev1.ListJobsResponse{Limit: int32(query.limit), Offset: int32(query.offset)}
	var board, counted *tsunev1.ListJobsResponse
	want := query.limit
	for _, group := range groupOrder {
		if !slices.Contains(query.groups, group) {
			continue
		}
		skip := max(query.offset-int(answer.Total), 0)
		var part *tsunev1.ListJobsResponse
		var err error
		if states, ended := statesOfEndedGroup[group]; ended {
			part, err = query.endedPart(ctx, client, states, skip, want)
		} else {
			if board == nil {
				board, err = query.board(ctx, client)
			}
			part = activePart(board, group, skip)
		}
		if err != nil {
			return nil, err
		}
		if counted == nil && part.Counts != nil {
			counted = part
		}
		answer.Total += part.Total
		for _, job := range part.Jobs[:min(len(part.Jobs), want)] {
			want--
			// A job can move to another group between two reads.
			if !slices.ContainsFunc(answer.Jobs, func(listed *tsunev1.Job) bool { return listed.Id == job.Id }) {
				answer.Jobs = append(answer.Jobs, job)
			}
		}
	}
	if counted == nil {
		var err error
		if counted, err = query.page(ctx, client, query.states, 1, 0); err != nil {
			return nil, err
		}
	}
	answer.Counts, answer.Sources = counted.Counts, counted.Sources
	answer.HasMore = query.offset+query.limit-want < int(answer.Total)
	return answer, nil
}

func (q jobQuery) endedPart(ctx context.Context, client tsunev1connect.JobServiceClient, states []tsunev1.JobState, skip, want int) (*tsunev1.ListJobsResponse, error) {
	if len(q.states) > 0 {
		states = slices.DeleteFunc(slices.Clone(states), func(state tsunev1.JobState) bool { return !slices.Contains(q.states, state) })
	}
	if len(states) == 0 {
		return &tsunev1.ListJobsResponse{}, nil
	}
	// A full page still needs the total of this group, and a limit of 0 is the default of the server.
	return q.page(ctx, client, states, max(want, 1), skip)
}

func activePart(board *tsunev1.ListJobsResponse, group tsunev1.JobGroup, skip int) *tsunev1.ListJobsResponse {
	var found []*tsunev1.Job
	for _, job := range board.GetJobs() {
		if job.Group == group {
			found = append(found, job)
		}
	}
	return &tsunev1.ListJobsResponse{Jobs: found[min(skip, len(found)):], Total: int32(len(found)), Counts: board.GetCounts(), Sources: board.GetSources()}
}

func (q jobQuery) note(list *tsunev1.ListJobsResponse) string {
	filtered := q.repository != "" || q.source != "" || len(q.states) > 0
	shown, total := len(list.Jobs), int(list.Total)
	switch {
	case shown == 0 && q.offset > 0 && total > 0:
		return fmt.Sprintf("--offset %d skips each of the %d jobs.", q.offset, total)
	case shown == 0 && !filtered && slices.Equal(q.groups, groupOrder[:1]):
		return "No job needs a person."
	case shown == 0 && (filtered || len(q.groups) > 0):
		return "No job matches."
	case shown == 0:
		return "There is no job that you can read."
	case !list.HasMore:
		return ""
	case q.paged || len(q.groups) > 0:
		return fmt.Sprintf("Jobs %d to %d of %d. Add --offset %d to see the next ones.", q.offset+1, q.offset+shown, total, q.offset+q.limit)
	}
	return fmt.Sprintf("Only the newest %d of the %d jobs that failed or ended are here. Add --all to see each job.", list.GetDoneLimit(), list.GetDoneTotal())
}

const titleColumn = "TITLE"

var jobColumns = []struct {
	name string
	cell func(*tsunev1.Job) string
}{
	{"ID", (*tsunev1.Job).GetId},
	{"GROUP", func(job *tsunev1.Job) string { return groupWord(job.Group) }},
	{"STATE", func(job *tsunev1.Job) string { return stateWord(job.State) }},
	{"REPOSITORY", (*tsunev1.Job).GetRepository},
	{"PIPELINE", (*tsunev1.Job).GetPipeline},
	{titleColumn, (*tsunev1.Job).GetTitle},
	{"UPDATED", func(job *tsunev1.Job) string { return shownTime(job.UpdatedAt) }},
}

func printJobs(out io.Writer, list []*tsunev1.Job, terminal int) {
	jobs := table{cut: titleColumn, atLeast: minTitleWidth, leftOut: []string{"PIPELINE", "UPDATED", "REPOSITORY", "STATE"}, terminal: terminal}
	for _, column := range jobColumns {
		cells := []string{column.name}
		for _, job := range list {
			cells = append(cells, cmp.Or(oneLine(column.cell(job)), "-"))
		}
		jobs.columns = append(jobs.columns, tableColumn{column.name, cells})
	}
	for _, line := range jobs.lines() {
		fmt.Fprintln(out, line)
	}
}
