package engine

import (
	"testing"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// A run carries the issue its job works on, the way the job's pull request names it, so
// jidoka pr open can link and close it. A job that works on no issue carries none.
func TestARunCarriesTheIssueItsJobWorksOn(t *testing.T) {
	for _, test := range []struct {
		name string
		job  jobstore.NewJob
		want string
	}{
		{name: "GitHub Issues", job: jobstore.NewJob{Source: "github", Origin: "github", SourceKey: "github:owner/repo#12"}, want: "#12"},
		{name: "Forgejo", job: jobstore.NewJob{Source: "forgejo", Origin: "forgejo", SourceKey: "forgejo:owner/repo#3"}, want: "#3"},
		{
			name: "Linear",
			job: jobstore.NewJob{Source: "linear", Origin: "linear", SourceKey: "linear:7f2c1e9a",
				SourceURL: "https://linear.app/acme/issue/ENG-123/fix-the-export"},
			want: "ENG-123",
		},
		{name: "an issue number", job: jobstore.NewJob{Source: "api", Origin: jobstore.OriginAPI, IssueNumber: 42, SourceKey: "api:issue-42"}, want: "#42"},
		{name: "an issue no pull request can name", job: jobstore.NewJob{Source: "github", Origin: "github", SourceKey: "github:own er/tracker#5"}},
		{name: "a prompt", job: jobstore.NewJob{Source: "api", Origin: jobstore.OriginAPI, SourceKey: "run:ui-1"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			job := test.job
			job.Repo, job.Title, job.Body, job.Agent, job.CreatedBy = "owner/repo", "Title", "THE REQUEST", "default", "alice"
			if _, _, err := e.Store.CreateJob(t.Context(), job); err != nil {
				t.Fatal(err)
			}
			if request := assignRun(t, e); request.Issue != test.want {
				t.Fatalf("the run names issue %q, want %q", request.Issue, test.want)
			}
		})
	}
}
