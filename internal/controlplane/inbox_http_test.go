package controlplane_test

import (
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/jobs"
)

func inboxOf(t *testing.T, by *planetest.Client, request *tsunev1.ListJobsRequest) (*tsunev1.ListJobsResponse, []string) {
	t.Helper()
	request.View = tsunev1.JobListView_JOB_LIST_VIEW_INBOX
	list := planetest.Must(t, by.Jobs.ListJobs, request)
	ids := make([]string, 0, len(list.Jobs))
	for _, job := range list.Jobs {
		ids = append(ids, job.Id)
	}
	return list, ids
}

func TestTheInboxListsWhatNeedsAPersonThenWhatFailed(t *testing.T) {
	at := newGroupedJobs(t)
	list, ids := inboxOf(t, at.Operator, &tsunev1.ListJobsRequest{})
	var groups []tsunev1.JobGroup
	for _, job := range list.Jobs {
		groups = append(groups, job.Group)
		if want := at.groups[job.Id]; job.Group != want {
			t.Errorf("job %s, which is %s, is in %s, want %s", job.Id, job.State, job.Group, want)
		}
	}
	if want := []tsunev1.JobGroup{needsPerson, needsPerson, groupFailed}; !slices.Equal(groups, want) {
		t.Fatalf("the inbox has the groups %v, want %v", groups, want)
	}
	if list.Jobs[0].State != tsunev1.JobState_JOB_STATE_WAITING || list.Jobs[1].State != tsunev1.JobState_JOB_STATE_PR_READY {
		t.Errorf("the inbox starts with %s and %s, want the gate, which waits longer, and then the held pull request", list.Jobs[0].State, list.Jobs[1].State)
	}
	if list.Total != 3 || list.HasMore || list.Limit != 200 || list.DoneTotal != nil || list.DoneLimit != nil {
		t.Errorf("total=%d has_more=%v limit=%d done_total=%v done_limit=%v, want 3 jobs, no more, and nothing of the board", list.Total, list.HasMore, list.Limit, list.DoneTotal, list.DoneLimit)
	}
	if all := listed(t, at.Plane, &tsunev1.ListJobsRequest{}); !proto.Equal(list.Counts, all.Counts) || !slices.Equal(list.Sources, all.Sources) {
		t.Errorf("counts = %v from %q, want those of the list, %v from %q", list.Counts, list.Sources, all.Counts, all.Sources)
	}

	first, firstIDs := inboxOf(t, at.Operator, &tsunev1.ListJobsRequest{Limit: 2})
	rest, restIDs := inboxOf(t, at.Operator, &tsunev1.ListJobsRequest{Limit: 2, Offset: 2})
	if !first.HasMore || first.Total != 3 || rest.HasMore || rest.Offset != 2 || !slices.Equal(slices.Concat(firstIDs, restIDs), ids) {
		t.Errorf("the pages are %v (has_more=%v) and %v (has_more=%v), want %v in two pages", firstIDs, first.HasMore, restIDs, rest.HasMore, ids)
	}
	if _, waiting := inboxOf(t, at.Operator, &tsunev1.ListJobsRequest{States: []tsunev1.JobState{tsunev1.JobState_JOB_STATE_WAITING}}); !slices.Equal(waiting, ids[:1]) {
		t.Errorf("the waiting jobs of the inbox are %v, want %v", waiting, ids[:1])
	}
}

func TestAFailureIsInTheInboxForSevenDays(t *testing.T) {
	clock := planetest.NewClock(time.Now())
	p := planetest.Start(t, planetest.Options{Clock: clock})
	job := p.StartJob(t, planetest.NewJob("breaks"))
	runner := p.NewRunner(t, "runner-1")
	runner.Complete(t, runner.Next(t).RunID, broken)
	p.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_FAILED)
	for _, step := range []struct {
		after time.Duration
		want  []string
	}{{0, []string{job.Id}}, {jobs.FailedInInbox, []string{job.Id}}, {time.Second, nil}} {
		clock.Advance(step.after)
		if list, ids := inboxOf(t, p.Operator, &tsunev1.ListJobsRequest{}); !slices.Equal(ids, step.want) || int(list.Total) != len(step.want) || list.Counts.Failed != 1 {
			t.Errorf("%s later the inbox has %v, total=%d, failed=%d, want %v and the failure in the counts", step.after, ids, list.Total, list.Counts.Failed, step.want)
		}
	}
	if all := listed(t, p, &tsunev1.ListJobsRequest{}); all.Total != 1 {
		t.Errorf("the list has %d jobs, want the old failure to stay in it", all.Total)
	}
}

func TestTheInboxHasOnlyTheJobsAPersonMayRead(t *testing.T) {
	p := newTwoReposWith(t, planetest.Pipelines(gated()))
	runner := p.NewRunner(t, "runner-1")
	for range 2 {
		run := runner.Next(t)
		runner.Complete(t, run.RunID, pausedAtTheSpec("Go?"))
		p.WaitForState(t, run.JobID, tsunev1.JobState_JOB_STATE_WAITING)
	}
	for _, repository := range []string{planetest.Repository, secretRepo} {
		queued := planetest.NewJob("queued in " + repository)
		queued.Repository = repository
		p.StartJob(t, queued)
	}
	for name, test := range map[string]struct {
		by         *planetest.Client
		repository string
		want       []string
	}{
		"the operator":                       {p.Operator, "", []string{p.open.Id, p.secret.Id}},
		"the operator in one repository":     {p.Operator, secretRepo, []string{p.secret.Id}},
		"the member":                         {p.dev, "", []string{p.open.Id}},
		"the member in the other repository": {p.dev, secretRepo, nil},
	} {
		t.Run(name, func(t *testing.T) {
			list, ids := inboxOf(t, test.by, &tsunev1.ListJobsRequest{Repository: test.repository})
			slices.Sort(ids)
			slices.Sort(test.want)
			if !slices.Equal(ids, test.want) || int(list.Total) != len(test.want) || int(list.Counts.NeedsPerson) != len(test.want) {
				t.Errorf("the inbox has %v, total=%d, needs_person=%d, want %v", ids, list.Total, list.Counts.NeedsPerson, test.want)
			}
		})
	}
}

func TestTheInboxTakesAPageOfAtMostTwoHundredJobs(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	for name, request := range map[string]*tsunev1.ListJobsRequest{
		"a limit over the cap": {Limit: 201},
		"a negative limit":     {Limit: -1},
		"a negative offset":    {Offset: -1},
	} {
		request.View = tsunev1.JobListView_JOB_LIST_VIEW_INBOX
		if _, err := planetest.Call(t, p.Operator.Jobs.ListJobs, request); planetest.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v, want INVALID_ARGUMENT", name, err)
		}
	}
}
