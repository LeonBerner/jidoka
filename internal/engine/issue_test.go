package engine

import (
	"testing"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// A run carries the issue its job works on as its pull request names it, and
// a job with no issue carries none.
func TestARunCarriesItsJobsIssue(t *testing.T) {
	for _, test := range []struct {
		name string
		job  jobstore.NewJob
		want string
	}{
		{
			name: "a GitHub issue",
			job:  jobstore.NewJob{Source: "github", Origin: "github", Repo: "owner/repo", SourceKey: "github:owner/repo#12"},
			want: "#12",
		},
		{
			name: "a GitHub issue of another repository",
			job:  jobstore.NewJob{Source: "github", Origin: "github", Repo: "owner/repo", SourceKey: "github:owner/other#12"},
			want: "owner/other#12",
		},
		{
			name: "a GitHub issue named in another case",
			job:  jobstore.NewJob{Source: "github", Origin: "github", Repo: "Owner/Repo", SourceKey: "github:owner/repo#12"},
			want: "#12",
		},
		{
			name: "a Forgejo issue",
			job:  jobstore.NewJob{Source: "forgejo", Origin: "forgejo", Repo: "git.example.test/owner/app", SourceKey: "forgejo:git.example.test/owner/app#4"},
			want: "#4",
		},
		{
			name: "a Forgejo issue on another forge",
			job:  jobstore.NewJob{Source: "forgejo", Origin: "forgejo", Repo: "git.example.test/owner/app", SourceKey: "forgejo:git.other.test/owner/app#4"},
			want: "",
		},
		{
			name: "a Linear issue",
			job: jobstore.NewJob{
				Source: "linear", Origin: "linear", Repo: "owner/repo", SourceKey: "linear:5f0c2a9e-issue-id",
				SourceURL: "https://linear.app/acme/issue/ENG-123/fix-the-export",
			},
			want: "ENG-123",
		},
		{
			name: "a job started from an issue number",
			job:  jobstore.NewJob{Source: "api", Origin: jobstore.OriginAPI, Repo: "owner/repo", IssueNumber: 12, SourceKey: "api:issue-12"},
			want: "#12",
		},
		{
			name: "a prompt",
			job:  jobstore.NewJob{Source: "run", Origin: jobstore.OriginWeb, Repo: "owner/repo", SourceKey: "run:ui-prompt"},
			want: "",
		},
		{
			name: "a schedule",
			job:  jobstore.NewJob{Source: "schedule:nightly", Origin: jobstore.OriginSchedule, Repo: "owner/repo", SourceKey: "schedule:nightly:1"},
			want: "",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newEngine(t)
			job := test.job
			job.Title, job.Body, job.Agent, job.CreatedBy = "Title", "THE REQUEST", "default", "alice"
			if _, _, err := e.Store.CreateJob(t.Context(), job); err != nil {
				t.Fatal(err)
			}
			if got := assignRun(t, e).Issue; got != test.want {
				t.Fatalf("Issue = %q, want %q", got, test.want)
			}
		})
	}
}

func TestAnEvalRunCarriesNoIssue(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(quickPipeline, "current rules")))
	candidate, err := e.Candidate(sourcesWith(candidatePipeline, "candidate rules"))
	if err != nil {
		t.Fatal(err)
	}
	newEvalJob(t, e, candidate.Snapshot)
	if got := assignRun(t, e).Issue; got != "" {
		t.Fatalf("Issue = %q, want none", got)
	}
}
