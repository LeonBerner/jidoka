package engine

import (
	"testing"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// A run carries its job's issue, as its pull request's body names it, so
// jidoka pr open can close it: a GitHub Issues, Forgejo or Linear job's, and
// that of a job started from an issue number. A prompt's job carries none.
func TestAssignCarriesTheJobsIssue(t *testing.T) {
	for _, test := range []struct {
		name string
		job  jobstore.NewJob
		want string
	}{
		{name: "prompt", job: jobstore.NewJob{Source: "api", Repo: "owner/repo", SourceKey: "api:prompt"}},
		{name: "issue number", job: jobstore.NewJob{Source: "api", Origin: jobstore.OriginAPI, Repo: "owner/repo", IssueNumber: 12, SourceKey: "api:issue"}, want: "#12"},
		{name: "github issues", job: jobstore.NewJob{Source: "github", Origin: "github", Repo: "owner/repo", SourceKey: "github:owner/repo#12"}, want: "#12"},
		{name: "forgejo", job: jobstore.NewJob{Source: "forgejo", Origin: "forgejo", Repo: "forgejo.test/owner/app", SourceKey: "forgejo:forgejo.test/owner/app#7"}, want: "#7"},
		{name: "linear", job: jobstore.NewJob{Source: "linear", Origin: "linear", Repo: "owner/repo", SourceKey: "linear:9f1c2b", SourceURL: "https://linear.app/acme/issue/ENG-123/fix-it"}, want: "ENG-123"},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			job := test.job
			job.Title, job.Body, job.Agent, job.CreatedBy = "Title", "THE REQUEST", "default", "alice"
			if _, _, err := e.Store.CreateJob(t.Context(), job); err != nil {
				t.Fatal(err)
			}
			if request := assignRun(t, e); request.Issue != test.want {
				t.Fatalf("issue = %q, want %q", request.Issue, test.want)
			}
		})
	}
}
