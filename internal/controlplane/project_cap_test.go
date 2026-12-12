package controlplane

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func capOf(limit int) config.Project { return config.Project{MaxRunningJobs: &limit} }

// listing makes config.yaml list repositories, with projects' settings.
func (f *fixture) listing(repositories []string, projects map[string]config.Project) {
	f.server.mu.Lock()
	defer f.server.mu.Unlock()
	f.server.config.GitHub.Repositories = repositories
	f.server.config.Projects = projects
	f.server.intake.Update(f.server.config.Server.EffectiveDefaultPipeline(), repositories, f.server.factory.Pipeline)
}

// A project's cap comes from config.yaml for a repository it lists, even one
// also added in the web app, and from Settings for one only the web app added.
func TestAProjectsCapComesFromTheFileThatListsItOrFromSettings(t *testing.T) {
	f := newFixture(t)
	f.listing([]string{"owner/repo", "owner/listed"}, map[string]config.Project{"owner/repo": capOf(2), "owner/listed": {}})
	for repository, limit := range map[string]int{"Owner/Listed": 5, "owner/app": 1, "owner/free": 0} {
		if err := f.server.factoryStore.AddProject(t.Context(), repository, "alice"); err != nil {
			t.Fatal(err)
		}
		if limit > 0 {
			if _, err := f.server.factoryStore.SetProjectCap(t.Context(), repository, &limit); err != nil {
				t.Fatal(err)
			}
		}
	}
	caps, err := f.server.projectCaps(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := (jobstore.ProjectCaps{"owner/repo": 2, "owner/app": 1}); !maps.Equal(caps, want) {
		t.Fatalf("caps = %v, want %v", caps, want)
	}
}

func TestAReloadNamesEachProjectCapItChanges(t *testing.T) {
	before := map[string]config.Project{"owner/a": capOf(1), "owner/b": capOf(2), "owner/c": {}}
	after := map[string]config.Project{"owner/a": capOf(1), "owner/b": capOf(3), "owner/d": capOf(1)}
	want := []string{
		"projects.owner/b.max_running_jobs: 2 -> 3",
		"projects.owner/d.max_running_jobs: none -> 1",
	}
	if got := diffProjectCaps(before, after); !slices.Equal(got, want) {
		t.Fatalf("changes = %q, want %q", got, want)
	}
}

// setProjectCap sets a project's cap as the fixture's token, and returns the
// setup after it, or the call's error. A nil limit clears it.
func (f *fixture) setProjectCap(t *testing.T, repository string, limit *int32) (*jidokav1.Setup, error) {
	t.Helper()
	request := &jidokav1.SetProjectCapRequest{Repository: repository, MaxRunningJobs: limit}
	response, err := f.setupClient().SetProjectCap(t.Context(), withToken(connect.NewRequest(request), f.token))
	if err != nil {
		return nil, err
	}
	return response.Msg.Setup, nil
}

// capsIn is each project's cap in setup, by name, with 0 for none.
func capsIn(setup *jidokav1.Setup) map[string]int32 {
	caps := map[string]int32{}
	for _, project := range setup.Projects {
		caps[project.Repository] = project.GetMaxRunningJobs()
	}
	return caps
}

// Settings sets and clears the cap of a project added in the web app, and
// shows the cap config.yaml gives a project it lists, which only the file sets.
func TestSettingsSetsTheCapOfAProjectAddedInTheApp(t *testing.T) {
	f := newFixture(t)
	f.listing([]string{"owner/repo"}, map[string]config.Project{"owner/repo": capOf(3)})
	if _, err := f.addProject(t, "owner/app"); err != nil {
		t.Fatal(err)
	}
	setup, err := f.setProjectCap(t, "Owner/App", new(int32(2)))
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]int32{"owner/repo": 3, "owner/app": 2}; !maps.Equal(capsIn(setup), want) {
		t.Fatalf("caps = %v, want %v", capsIn(setup), want)
	}
	if setup, err = f.setProjectCap(t, "owner/app", nil); err != nil || capsIn(setup)["owner/app"] != 0 {
		t.Fatalf("caps after clearing = %v, err = %v", capsIn(setup), err)
	}

	for _, refused := range []struct {
		repository string
		limit      *int32
		code       connect.Code
	}{
		{"owner/repo", new(int32(1)), connect.CodeFailedPrecondition},
		{"owner/unknown", new(int32(1)), connect.CodeNotFound},
		{"owner/app", new(int32(0)), connect.CodeInvalidArgument},
	} {
		_, err := f.setProjectCap(t, refused.repository, refused.limit)
		var connectErr *connect.Error
		if !errors.As(err, &connectErr) || connectErr.Code() != refused.code {
			t.Fatalf("setting the cap of %s to %v: err = %v, want %s", refused.repository, refused.limit, err, refused.code)
		}
	}
}

// The job page and the board say a queued job waits for its project's cap
// while the project's other job holds its one place, and stop saying so once
// that job stops working.
func TestAJobSaysItWaitsForItsProjectsCap(t *testing.T) {
	f := newFixture(t)
	f.listing([]string{"owner/repo"}, map[string]config.Project{"owner/repo": capOf(1)})
	first := f.queueRun(t)
	second, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{Source: "api", Repo: "owner/repo", Title: "T", Body: "Do it", Agent: "default", CreatedBy: "alice", SourceKey: "second"})
	if err != nil {
		t.Fatal(err)
	}
	advance(t, f.server.engine, second.ID)
	if run := f.nextRun(t, f.token, stepsHello); run != nil {
		t.Fatalf("the runner was given a run of %s past its project's cap", run.JobID)
	}
	if got := f.getJob(t, second.ID).WaitingForProjectCap; got != 1 {
		t.Fatalf("the waiting job's page says it waits for a cap of %d, want 1", got)
	}
	if got := f.getJob(t, first.JobID).WaitingForProjectCap; got != 0 {
		t.Fatalf("the running job's page says it waits for a cap of %d", got)
	}
	capped := &jidokav1.WaitReason{Reason: &jidokav1.WaitReason_ProjectCap{ProjectCap: &jidokav1.ProjectCap{Repository: "owner/repo", Cap: 1, Held: 1}}}
	busy := &jidokav1.WaitReason{Reason: &jidokav1.WaitReason_RunnersBusy{RunnersBusy: &jidokav1.RunnersBusy{Runners: []string{"runner-1"}}}}
	if got := f.jobDetail(t, second.ID).Wait; !proto.Equal(got, &jidokav1.QueueWait{Reasons: []*jidokav1.WaitReason{capped, busy}}) {
		t.Fatalf("the waiting job waits for %v, want the cap of owner/repo with its one place held, then runner-1's one slot", got)
	}
	if got := f.jobDetail(t, first.JobID).Wait; got != nil {
		t.Fatalf("the running job's page says it waits for %v", got)
	}
	board := f.jobList(t, &jidokav1.ListJobsRequest{View: jidokav1.JobListView_JOB_LIST_VIEW_BOARD})
	for _, job := range board.Jobs {
		if want := map[string]int32{second.ID: 1}[job.Id]; job.WaitingForProjectCap != want {
			t.Fatalf("the board says %s waits for a cap of %d, want %d", job.Id, job.WaitingForProjectCap, want)
		}
	}

	if _, err := f.cancelJob(t, first.JobID, f.token); err != nil {
		t.Fatal(err)
	}
	if got := f.getJob(t, second.ID).WaitingForProjectCap; got != 0 {
		t.Fatalf("once the first job stopped, the waiting job's page says it waits for a cap of %d", got)
	}
	if run := f.nextRun(t, f.token, stepsHello); run == nil || run.JobID != second.ID {
		t.Fatalf("the runner was given %+v, want the run of %s", run, second.ID)
	}
}
