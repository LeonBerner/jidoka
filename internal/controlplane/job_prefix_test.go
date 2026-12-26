package controlplane_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/identity"
)

var bothViews = []tsunev1.JobListView{tsunev1.JobListView_JOB_LIST_VIEW_LIST, tsunev1.JobListView_JOB_LIST_VIEW_BOARD}

func startingWith(t *testing.T, client *planetest.Client, view tsunev1.JobListView, prefix string) *tsunev1.ListJobsResponse {
	t.Helper()
	return planetest.Must(t, client.Jobs.ListJobs, &tsunev1.ListJobsRequest{View: view, IdPrefix: prefix})
}

func TestListJobsFindsJobsByTheStartOfTheID(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	var ids []string
	for _, key := range []string{"a", "b", "c"} {
		ids = append(ids, p.StartJob(t, planetest.NewJob(key)).Id)
	}
	for _, view := range bothViews {
		for _, id := range ids {
			for _, prefix := range []string{id, id[:len(id)-1], id[:10]} {
				found := startingWith(t, p.Operator, view, prefix)
				if len(found.Jobs) != 1 || found.Jobs[0].Id != id || found.Total != 1 || found.HasMore {
					t.Errorf("%v: %s finds %d jobs with a total of %d, want only %s", view, prefix, len(found.Jobs), found.Total, id)
				}
				if found.Counts.Queued+found.Counts.Running != int32(len(ids)) {
					t.Errorf("%v: the counts are %v, want each job there", view, found.Counts)
				}
			}
		}
		if none := startingWith(t, p.Operator, view, "j_0000000000000000"); len(none.Jobs) != 0 || none.Total != 0 {
			t.Errorf("%v: a start with no match finds %v", view, none.Jobs)
		}
		if elsewhere := planetest.Must(t, p.Operator.Jobs.ListJobs, &tsunev1.ListJobsRequest{View: view, IdPrefix: ids[0], Repository: "owner/other"}); len(elsewhere.Jobs) != 0 {
			t.Errorf("%v: the start of an ID finds a job that another filter leaves out", view)
		}
	}
}

func TestListJobsRefusesAStartThatIsNoStartOfAnID(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	id := p.StartJob(t, planetest.NewJob("a")).Id
	for _, view := range bothViews {
		for _, prefix := range []string{"j", "j_", id[:5], id[2:], "J_" + id[2:], "j_ABCD", "j_%%%%", "j_____", id[:6] + "%", id[:6] + "_", "run_5be2", " " + id, id + "\n"} {
			answer, err := planetest.Call(t, p.Operator.Jobs.ListJobs, &tsunev1.ListJobsRequest{View: view, IdPrefix: prefix})
			if planetest.CodeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("%v: %q gives %d jobs, %v; want INVALID_ARGUMENT", view, prefix, len(answer.GetJobs()), err)
			}
		}
	}
}

func TestTheStartOfAnIDDoesNotShowAJobThatAPersonMayNotRead(t *testing.T) {
	p := newTwoRepos(t)
	for _, view := range bothViews {
		if found := startingWith(t, p.dev, view, p.open.Id[:12]); len(found.Jobs) != 1 || found.Jobs[0].Id != p.open.Id {
			t.Errorf("%v: found %v, want the open job", view, found.Jobs)
		}
		if found := startingWith(t, p.dev, view, p.secret.Id); len(found.Jobs) != 0 || found.Total != 0 {
			t.Errorf("%v: found %v with a total of %d, want nothing of owner/secret", view, found.Jobs, found.Total)
		}
	}
	later := newTwoRepos(t)
	later.github.SetPermission(secretRepo, "2", forge.PermissionRead)
	if found := startingWith(t, later.dev, bothViews[0], later.secret.Id[:12]); len(found.Jobs) != 1 {
		t.Errorf("found %v, want the job once the forge lets the person read it", found.Jobs)
	}
}

func TestTheStartOfAnIDIsUnavailableWhileTheForgeIsSilent(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	member := p.TokenOf(t, p.NewTeam(t).Member, identity.ScopeRun)
	id := p.StartJob(t, planetest.NewJob("a")).Id
	p.GitHub.FailOn("permission", "gh: Server Error (HTTP 502)")
	for _, view := range bothViews {
		for _, prefix := range []string{id[:10], "j_0000000000000000"} {
			if _, err := planetest.Call(t, member.Jobs.ListJobs, &tsunev1.ListJobsRequest{View: view, IdPrefix: prefix}); planetest.CodeOf(err) != connect.CodeUnavailable {
				t.Errorf("%v: %s gives %v, want UNAVAILABLE, also when no job has this ID", view, prefix, err)
			}
		}
		if found := startingWith(t, p.Operator, view, id[:10]); !slices.ContainsFunc(found.Jobs, func(job *tsunev1.Job) bool { return job.Id == id }) {
			t.Errorf("%v: the operator finds %v, want the job", view, found.Jobs)
		}
	}
}

func TestARepositoryThatIsGoneFromTheForgeDoesNotMakeAStartUnavailable(t *testing.T) {
	const goneRepo = "owner/gone"
	p := planetest.Start(t, planetest.Options{Config: func(settings *config.Config) {
		settings.GitHub.Repositories = []string{planetest.Repository, goneRepo}
	}})
	member := p.TokenOf(t, p.NewTeam(t).Member, identity.ScopeRun)
	request := planetest.NewJob("a")
	request.Repository = goneRepo
	gone := p.StartJob(t, request).Id
	p.GitHub.FailOn("repos/"+goneRepo, "gh: Not Found (HTTP 404)")
	for _, view := range bothViews {
		for _, prefix := range []string{gone[:10], "j_0000"} {
			if found := startingWith(t, member, view, prefix); len(found.Jobs) != 0 || found.Total != 0 {
				t.Errorf("%v: %s finds %v, want nothing", view, prefix, found.Jobs)
			}
		}
	}
}

func TestAStartThatIsUnavailableSaysWhatToDo(t *testing.T) {
	p := newTwoRepos(t)
	p.github.PermissionFunc = func(context.Context, forge.RepoRef, forge.Account) (forge.Permission, error) {
		return "", forge.Classify(forge.Transient, errors.New("bad gateway"))
	}
	_, err := planetest.Call(t, p.dev.Jobs.ListJobs, &tsunev1.ListJobsRequest{IdPrefix: "j_0000"})
	if planetest.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("err = %v, want UNAVAILABLE", err)
	}
	for _, want := range []string{"found no job that starts with j_0000", "a forge did not answer about some repositories", "Try again in a minute"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error is %q, want %q in it", err, want)
		}
	}
	if strings.Contains(err.Error(), secretRepo) {
		t.Errorf("the error is %q, want no name of a repository", err)
	}
}
