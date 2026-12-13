package engine

import (
	"testing"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// A run carries how its job's pull request names the issue the job works on:
// #N for an issue of the job's repository, owner/repo#N for one of another, a
// Linear issue's identifier, and nothing for a job that works on no issue.
func TestARunCarriesTheIssueItsJobWorksOn(t *testing.T) {
	e := newEngine(t)
	made := map[string]string{}
	for _, test := range []struct {
		want string
		job  jobstore.NewJob
	}{
		{want: "#12", job: jobstore.NewJob{Source: "github", Repo: "owner/repo", SourceKey: "github:owner/repo#12"}},
		{want: "#13", job: jobstore.NewJob{Source: "github", Repo: "Owner/Repo", SourceKey: "github:owner/repo#13"}},
		{want: "owner/other#14", job: jobstore.NewJob{Source: "github", Repo: "owner/repo", SourceKey: "github:owner/other#14"}},
		{want: "#5", job: jobstore.NewJob{Source: "forgejo", Repo: "forgejo.test/owner/app", SourceKey: "forgejo:forgejo.test/owner/app#5"}},
		{want: "ENG-123", job: jobstore.NewJob{Source: "linear", Repo: "owner/repo", SourceKey: "linear:5f0c", SourceURL: "https://linear.app/acme/issue/ENG-123/fix-the-export"}},
		{want: "", job: jobstore.NewJob{Source: "linear", Repo: "owner/repo", SourceKey: "linear:5f0d", SourceURL: "https://linear.app/acme/project/export"}},
		{want: "#42", job: jobstore.NewJob{Source: "api", Origin: jobstore.OriginAPI, Repo: "owner/repo", IssueNumber: 42, SourceKey: "api:issue-42"}},
		{want: "", job: jobstore.NewJob{Source: "api", Repo: "owner/repo", SourceKey: "api:prompt"}},
		{want: "", job: jobstore.NewJob{Source: "schedule:nightly", Repo: "owner/repo", SourceKey: "schedule:nightly:1"}},
	} {
		test.job.Title, test.job.Body, test.job.Agent, test.job.CreatedBy = "Title", "THE REQUEST", "default", "alice"
		job, _, err := e.Store.CreateJob(t.Context(), test.job)
		if err != nil {
			t.Fatal(err)
		}
		made[job.ID] = test.want
	}
	queueRuns(t, e)
	for id, request := range assignEach(t, e, len(made)) {
		if request.Issue != made[id] {
			t.Errorf("the run of %s carries issue %q, want %q", jobOf(t, e, id).Source, request.Issue, made[id])
		}
	}
}
