package engine_test

import (
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// A person can open a pull request from the job's branch into another base.
func TestAPullRequestIntoAnotherBaseIsNeverTheJobs(t *testing.T) {
	for name, base := range map[string]string{"the default branch": "", "a base of the job's own": "release/1.2"} {
		t.Run(name, func(t *testing.T) {
			e := newEngine(t)
			job := newJob(t, e, jobstore.NewJob{BaseBranch: base})
			fakeForge(e).SetPRInto("owner/repo", job.Branch(), base, &forge.PR{Number: 42})
			prReady(t, e, job)
			if got := jobOf(t, e, job.ID); got.PRNumber != 42 {
				t.Fatalf("the job recorded pull request #%d, want its own #42", got.PRNumber)
			}

			other := newJob(t, e, jobstore.NewJob{BaseBranch: base, SourceKey: "run:other"})
			fakeForge(e).SetPRInto("owner/repo", other.Branch(), "release-2", &forge.PR{Number: 43, Merged: true})
			complete(t, e, assignRun(t, e).RunID, succeed("pr_ready", "Opened"))
			if got := jobOf(t, e, other.ID); got.PRNumber != 0 || got.PRState != "" {
				t.Fatalf("the job took the pull request into release-2 for its own: %+v", got)
			}
		})
	}
}

// A person can change the base of the job's pull request on the forge.
func TestTheRecordedPullRequestStaysTheJobsWhenItsBaseChanges(t *testing.T) {
	e := newEngine(t)
	job := newJob(t, e, jobstore.NewJob{})
	fakeForge(e).SetPR("owner/repo", job.Branch(), &forge.PR{Number: 42})
	prReady(t, e, job)

	merged := time.Date(2026, 11, 20, 10, 30, 0, 0, time.UTC)
	fakeForge(e).SetPR("owner/repo", job.Branch(), nil)
	fakeForge(e).SetPRInto("owner/repo", job.Branch(), "release-2", &forge.PR{Number: 42, Merged: true, ChangedAt: merged})
	checkPRs(t, e)
	if got := jobOf(t, e, job.ID); got.PRNumber != 42 || got.PRState != jobs.PRMerged || got.State != jobs.Done {
		t.Fatalf("the job lost its pull request when the base changed: %+v", got)
	}
}

func TestTheRecordedPullRequestIsTheJobsOnlyWithTheJobsBranch(t *testing.T) {
	const repo = "owner/repo"
	for name, tc := range map[string]struct {
		set   func(fake *forgetest.Forge, branch string)
		want  int
		state jobs.PRState
	}{
		"the recorded one has another head": {func(fake *forgetest.Forge, branch string) {
			fake.SetPRInto(repo, "feature", "", &forge.PR{Number: 42, Merged: true})
		}, 42, jobs.PROpen},
		"a later run opened another": {func(fake *forgetest.Forge, branch string) {
			fake.SetPRInto(repo, branch, "release-2", &forge.PR{Number: 42, Closed: true})
			fake.SetPRInto(repo, branch, "", &forge.PR{Number: 43})
		}, 43, jobs.PROpen},
		"the recorded one merged after an older one": {func(fake *forgetest.Forge, branch string) {
			fake.SetPRInto(repo, branch, "release-2", &forge.PR{Number: 42, Merged: true})
			fake.SetPRInto(repo, branch, "", &forge.PR{Number: 41, Closed: true})
		}, 42, jobs.PRMerged},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEngine(t)
			job := newJob(t, e, jobstore.NewJob{})
			fakeForge(e).SetPR(repo, job.Branch(), &forge.PR{Number: 42})
			prReady(t, e, job)
			fakeForge(e).SetPR(repo, job.Branch(), nil)
			tc.set(fakeForge(e), job.Branch())
			checkPRs(t, e)
			if got := jobOf(t, e, job.ID); got.PRNumber != tc.want || got.PRState != tc.state {
				t.Fatalf("the job has pull request #%d %s, want #%d %s", got.PRNumber, got.PRState, tc.want, tc.state)
			}
		})
	}
}
