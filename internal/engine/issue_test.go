package engine

import (
	"testing"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// A run carries the issue its job works on, which steps read as JIDOKA_ISSUE
// and jidoka pr open links the pull request to. A job with no issue carries
// none.
func TestARunCarriesItsJobsIssue(t *testing.T) {
	job := func(source, origin, key string) jobstore.NewJob {
		return jobstore.NewJob{
			Source: source, Origin: origin, Repo: "owner/repo", Title: "Title", Body: "Do the work",
			Agent: "default", CreatedBy: "alice", SourceKey: key,
		}
	}
	linear := job("linear", "linear", "linear:3f2a")
	linear.SourceURL = "https://linear.app/acme/issue/ENG-123/fix-the-export"
	forgejo := job("forgejo", "forgejo", "forgejo:git.example.com/owner/repo#7")
	forgejo.Repo = "git.example.com/owner/repo"
	numbered := job("api", jobstore.OriginAPI, "api:issue-34")
	numbered.IssueNumber = 34
	for _, test := range []struct {
		name string
		job  jobstore.NewJob
		want string
	}{
		{name: "github issues", job: job("github", "github", "github:owner/repo#12"), want: "#12"},
		{name: "forgejo", job: forgejo, want: "#7"},
		{name: "linear", job: linear, want: "ENG-123"},
		{name: "issue number", job: numbered, want: "#34"},
		{name: "prompt", job: job("run", jobstore.OriginAPI, "run:prompt"), want: ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			if _, _, err := e.Store.CreateJob(t.Context(), test.job); err != nil {
				t.Fatal(err)
			}
			if got := assignRun(t, e).Issue; got != test.want {
				t.Fatalf("issue = %q, want %q", got, test.want)
			}
		})
	}
}
