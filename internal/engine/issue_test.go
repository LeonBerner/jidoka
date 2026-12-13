package engine

import (
	"testing"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// A run carries its job's issue as its pull request names it, so the step's
// jidoka pr open can close it, and a job with no issue carries none.
func TestARunCarriesItsJobsIssue(t *testing.T) {
	for _, test := range []struct {
		name                           string
		source, origin, repo, key, url string
		issueNumber                    int
		want                           string
	}{
		{name: "GitHub Issues", source: "github", origin: "github", repo: "owner/repo", key: "github:owner/repo#12", want: "#12"},
		{name: "Forgejo", source: "forgejo", origin: "forgejo", repo: "forgejo.test/owner/repo", key: "forgejo:forgejo.test/owner/repo#7", want: "#7"},
		{name: "Linear", source: "linear", origin: "linear", repo: "owner/repo", key: "linear:9b2e", url: "https://linear.app/acme/issue/ENG-123/fix-it", want: "ENG-123"},
		{name: "an issue number", source: "api", origin: jobstore.OriginAPI, repo: "owner/repo", key: "api:numbered", issueNumber: 34, want: "#34"},
		{name: "a prompt", source: "api", origin: jobstore.OriginAPI, repo: "owner/repo", key: "api:prompt"},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			if _, _, err := e.Store.CreateJob(t.Context(), jobstore.NewJob{
				Source: test.source, Origin: test.origin, SourceURL: test.url, Repo: test.repo, IssueNumber: test.issueNumber,
				Title: "Title", Body: "Do the work", Agent: "default", CreatedBy: "alice", SourceKey: test.key,
			}); err != nil {
				t.Fatal(err)
			}
			if request := assignRun(t, e); request.Issue != test.want {
				t.Fatalf("request.Issue = %q, want %q", request.Issue, test.want)
			}
		})
	}
}
