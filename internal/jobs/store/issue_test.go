package jobstore

import "testing"

// A job's issue reference names the issue in the job's own repository by its
// number, an issue in another repository on the same forge by its full name,
// and a Linear issue by its identifier. A job with no issue, and an eval of a
// job with one, has none.
func TestIssueRefNamesTheIssueAJobWorksOn(t *testing.T) {
	store, saved := openStoreWithFactory(t)
	original := createJob(t, store, "api:prompt")
	for _, test := range []struct {
		name string
		job  NewJob
		want string
	}{
		{name: "a prompt", job: request("run:prompt")},
		{name: "an issue number", job: NewJob{Source: "api", Origin: OriginAPI, Repo: "owner/repo", IssueNumber: 12, SourceKey: "api:issue"}, want: "#12"},
		{name: "a GitHub issue", job: NewJob{Source: "github", Origin: "github", Repo: "owner/repo", SourceKey: "github:owner/repo#12"}, want: "#12"},
		{name: "a GitHub issue in another repository", job: NewJob{Source: "github", Origin: "github", Repo: "owner/app", SourceKey: "github:owner/repo#13"}, want: "owner/repo#13"},
		{name: "a GitHub issue on another forge", job: NewJob{Source: "github", Origin: "github", Repo: "forgejo.test/owner/repo", SourceKey: "github:owner/repo#14"}},
		{name: "a Forgejo issue", job: NewJob{Source: "forgejo", Origin: "forgejo", Repo: "forgejo.test/owner/repo", SourceKey: "forgejo:forgejo.test/owner/repo#7"}, want: "#7"},
		{
			name: "a Linear issue",
			job: NewJob{
				Source: "linear", Origin: "linear", Repo: "owner/repo", SourceKey: "linear:5f0c2a9e-issue-id",
				SourceURL: "https://linear.app/acme/issue/ENG-123/fix-the-export",
			},
			want: "ENG-123",
		},
		{name: "a Linear issue with no link", job: NewJob{Source: "linear", Origin: "linear", Repo: "owner/repo", SourceKey: "linear:6a1d3b0f-issue-id"}},
		{name: "a comment on a tracker's issue", job: NewJob{Source: "github", Origin: OriginAPI, Repo: "owner/repo", SourceKey: "github:owner/repo#15"}},
		{name: "an automation", job: NewJob{Source: "schedule:nightly", Repo: "owner/repo", SourceKey: "schedule:nightly:1"}},
		{name: "an eval", job: evalRequest("eval:hash-1:"+original.ID, original.ID, saved.ForRun("hash-1", []byte("candidate")))},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := test.job
			request.Title, request.Body, request.Agent, request.CreatedBy = "Title", "Do the work", "default", "alice"
			job, created, err := store.CreateJob(t.Context(), request)
			if err != nil || !created {
				t.Fatalf("created = %v, err = %v", created, err)
			}
			if got, err := store.IssueRef(t.Context(), job); err != nil || got != test.want {
				t.Fatalf("IssueRef = %q, %v, want %q", got, err, test.want)
			}
		})
	}
}
