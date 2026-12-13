package engine

import (
	"testing"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// A run of a job that works on an issue carries the issue, so its steps get it
// as JIDOKA_ISSUE and jidoka pr open links the pull request to it. A run of a
// prompt's job carries none.
func TestARunCarriesTheIssueItsJobWorksOn(t *testing.T) {
	for _, test := range []struct {
		name string
		job  jobstore.NewJob
		want string
	}{
		{name: "a prompt", job: jobstore.NewJob{Source: "run", Repo: "owner/repo", SourceKey: "run:prompt"}},
		{name: "an issue number", job: jobstore.NewJob{Source: "api", Origin: jobstore.OriginAPI, Repo: "owner/repo", IssueNumber: 12, SourceKey: "api:issue"}, want: "#12"},
		{name: "a GitHub issue", job: jobstore.NewJob{Source: "github", Origin: "github", Repo: "owner/repo", SourceKey: "github:owner/repo#12"}, want: "#12"},
		{name: "a Forgejo issue", job: jobstore.NewJob{Source: "forgejo", Origin: "forgejo", Repo: "forgejo.test/owner/repo", SourceKey: "forgejo:forgejo.test/owner/repo#7"}, want: "#7"},
		{
			name: "a Linear issue",
			job: jobstore.NewJob{
				Source: "linear", Origin: "linear", Repo: "owner/repo", SourceKey: "linear:5f0c2a9e-issue-id",
				SourceURL: "https://linear.app/acme/issue/ENG-123/fix-the-export",
			},
			want: "ENG-123",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			request := test.job
			request.Title, request.Body, request.Agent, request.CreatedBy = "Title", "THE REQUEST", "default", "alice"
			if _, _, err := e.Store.CreateJob(t.Context(), request); err != nil {
				t.Fatal(err)
			}
			if got := assignRun(t, e).Issue; got != test.want {
				t.Fatalf("issue = %q, want %q", got, test.want)
			}
		})
	}
}
