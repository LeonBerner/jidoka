package engine

import (
	"testing"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// A run carries the issue its job works on as the job's pull request names it:
// #12 in the job's own repository, owner/repo#12 in another, and the
// identifier of a Linear issue. A job with no issue carries none.
func TestARunCarriesTheIssueOfItsJob(t *testing.T) {
	for _, test := range []struct {
		name string
		job  jobstore.NewJob
		want string
	}{
		{
			name: "GitHub Issues",
			job:  jobstore.NewJob{Source: "github", Origin: "github", Repo: "owner/repo", SourceKey: "github:owner/repo#12"},
			want: "#12",
		},
		{
			name: "GitHub Issues in another repository",
			job:  jobstore.NewJob{Source: "github", Origin: "github", Repo: "owner/repo", SourceKey: "github:owner/issues#12"},
			want: "owner/issues#12",
		},
		{
			name: "Forgejo",
			job:  jobstore.NewJob{Source: "forgejo", Origin: "forgejo", Repo: "code.example.com/owner/repo", SourceKey: "forgejo:code.example.com/owner/repo#7"},
			want: "#7",
		},
		{
			name: "Linear",
			job:  jobstore.NewJob{Source: "linear", Origin: "linear", Repo: "owner/repo", SourceKey: "linear:0d9b5f3e-uuid", SourceURL: "https://linear.app/acme/issue/ENG-123/fix-the-export"},
			want: "ENG-123",
		},
		{
			name: "an issue number",
			job:  jobstore.NewJob{Source: "api", Origin: jobstore.OriginAPI, Repo: "owner/repo", IssueNumber: 350, SourceKey: "api:key"},
			want: "#350",
		},
		{
			name: "a prompt",
			job:  jobstore.NewJob{Source: "run", Repo: "owner/repo", SourceKey: "run:key"},
		},
		{
			name: "a schedule",
			job:  jobstore.NewJob{Source: "schedule:nightly", Repo: "owner/repo", SourceKey: "schedule:nightly:1"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			test.job.Title, test.job.Body, test.job.Agent, test.job.CreatedBy = "Title", "THE REQUEST", "default", "alice"
			if _, _, err := e.Store.CreateJob(t.Context(), test.job); err != nil {
				t.Fatal(err)
			}
			if request := assignRun(t, e); request.Issue != test.want {
				t.Fatalf("issue = %q, want %q", request.Issue, test.want)
			}
		})
	}
}
