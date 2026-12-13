package engine

import (
	"testing"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// A run carries the issue its job works on, the way the pull request's
// closing line names it, and a run of a job with no issue carries none.
func TestARunCarriesTheIssueItsJobWorksOn(t *testing.T) {
	for _, test := range []struct {
		name string
		job  jobstore.NewJob
		want string
	}{
		{name: "GitHub Issues", job: jobstore.NewJob{Source: "github", Origin: "github", SourceKey: "github:owner/repo#12"}, want: "#12"},
		{name: "Forgejo", job: jobstore.NewJob{Source: "forgejo", Origin: "forgejo", SourceKey: "forgejo:owner/repo#7"}, want: "#7"},
		{
			name: "Linear",
			job:  jobstore.NewJob{Source: "linear", Origin: "linear", SourceKey: "linear:uuid-1", SourceURL: "https://linear.app/acme/issue/ENG-123/fix-it"},
			want: "ENG-123",
		},
		{name: "an issue number", job: jobstore.NewJob{Source: "api", Origin: jobstore.OriginAPI, IssueNumber: 42, SourceKey: "api:issue"}, want: "#42"},
		{name: "a prompt", job: jobstore.NewJob{Source: "run", SourceKey: "run:prompt"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			request := test.job
			request.Repo, request.Title, request.Body, request.Agent, request.CreatedBy = "owner/repo", "Fix it", "Fix it", "default", "alice"
			if _, created, err := e.Store.CreateJob(t.Context(), request); err != nil || !created {
				t.Fatalf("created = %v, err = %v", created, err)
			}
			if run := assignRun(t, e); run.Issue != test.want {
				t.Fatalf("issue = %q, want %q", run.Issue, test.want)
			}
		})
	}
}
