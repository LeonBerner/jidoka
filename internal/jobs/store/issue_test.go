package jobstore

import "testing"

// A job's issue is named the way a pull request in the job's repository
// links it, and a job with no issue names none.
func TestIssueRef(t *testing.T) {
	for _, test := range []struct {
		name string
		job  Job
		key  string
		want string
	}{
		{name: "GitHub Issues", job: Job{Source: "github", Origin: "github", Repo: "owner/repo"}, key: "github:owner/repo#12", want: "#12"},
		{name: "GitHub Issues in any case", job: Job{Source: "github", Origin: "github", Repo: "Owner/Repo"}, key: "github:owner/repo#12", want: "#12"},
		{name: "an issue in another repository", job: Job{Source: "github", Origin: "github", Repo: "owner/app"}, key: "github:owner/repo#12", want: "owner/repo#12"},
		{name: "Forgejo", job: Job{Source: "forgejo", Origin: "forgejo", Repo: "forgejo.test/owner/repo"}, key: "forgejo:forgejo.test/owner/repo#7", want: "#7"},
		{name: "Forgejo in another repository", job: Job{Source: "forgejo", Origin: "forgejo", Repo: "forgejo.test/owner/app"}, key: "forgejo:forgejo.test/owner/repo#7", want: "owner/repo#7"},
		{
			name: "Linear",
			job:  Job{Source: "linear", Origin: "linear", Repo: "owner/repo", SourceURL: "https://linear.app/acme/issue/ENG-123/fix-the-export"},
			key:  "linear:4f1c-uuid", want: "ENG-123",
		},
		{name: "Linear without a link", job: Job{Source: "linear", Origin: "linear", Repo: "owner/repo"}, key: "linear:4f1c-uuid"},
		{name: "an issue number", job: Job{Source: "api", Origin: OriginAPI, Repo: "owner/repo", IssueNumber: 12}, key: "api:key-1", want: "#12"},
		{name: "a prompt", job: Job{Source: "api", Origin: OriginAPI, Repo: "owner/repo"}, key: "api:key-1"},
		{name: "the web app", job: Job{Source: "run", Origin: OriginWeb, Repo: "owner/repo"}, key: "run:ui-1"},
		{name: "a schedule", job: Job{Source: "schedule:nightly", Origin: OriginSchedule, Repo: "owner/repo"}, key: "schedule:nightly:1"},
		{name: "an eval", job: Job{Source: OriginEval, Origin: OriginEval, Repo: "owner/repo"}, key: "eval:hash:j_1"},
		{name: "a bad issue", job: Job{Source: "github", Origin: "github", Repo: "owner/repo"}, key: "github:owner/repo#x"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := issueRef(test.job, test.key); got != test.want {
				t.Fatalf("issueRef = %q, want %q", got, test.want)
			}
		})
	}
}

// A claimed run carries its job's issue, read from the request that made it.
func TestAClaimCarriesItsJobsIssue(t *testing.T) {
	store := openStore(t)
	tracked := request("github:owner/repo#12")
	tracked.Source, tracked.Origin = "github", "github"
	numbered := request("api:numbered")
	numbered.IssueNumber = 34
	for _, test := range []struct {
		job  NewJob
		want string
	}{
		{job: tracked, want: "#12"},
		{job: numbered, want: "#34"},
		{job: request("api:prompt")},
	} {
		job, _, err := store.CreateJob(t.Context(), test.job)
		if err != nil {
			t.Fatal(err)
		}
		if claim := claimRun(t, store, job); claim.Issue != test.want {
			t.Fatalf("%s: claim.Issue = %q, want %q", test.job.SourceKey, claim.Issue, test.want)
		}
	}
}
