package jobstore

import (
	"testing"

	"github.com/LeonBerner/jidoka/internal/jobs"
)

// A job's pull request names the issue the job works on the way its forge or tracker reads
// it, and a job that works on no issue, or replays one in an eval, names none.
func TestAJobNamesItsIssueTheWayItsForgeOrTrackerReadsIt(t *testing.T) {
	for _, test := range []struct {
		name string
		job  NewJob
		want string
	}{
		{
			name: "GitHub Issues",
			job:  NewJob{Source: "github", Origin: "github", SourceKey: "github:owner/repo#12"},
			want: "#12",
		},
		{
			name: "GitHub Issues in another case",
			job:  NewJob{Source: "github", Origin: "github", SourceKey: "github:Owner/Repo#12"},
			want: "#12",
		},
		{
			name: "GitHub Issues in another repository",
			job:  NewJob{Source: "github", Origin: "github", SourceKey: "github:owner/tracker#12"},
			want: "owner/tracker#12",
		},
		{
			name: "Forgejo",
			job:  NewJob{Source: "forgejo", Origin: "forgejo", Repo: "forgejo.test/owner/app", SourceKey: "forgejo:forgejo.test/owner/app#3"},
			want: "#3",
		},
		{
			name: "Forgejo in another repository",
			job:  NewJob{Source: "forgejo", Origin: "forgejo", Repo: "forgejo.test/owner/app", SourceKey: "forgejo:forgejo.test/owner/tracker#3"},
			want: "owner/tracker#3",
		},
		{
			name: "Linear",
			job: NewJob{Source: "linear", Origin: "linear", SourceKey: "linear:7f2c1e9a-uuid",
				SourceURL: "https://linear.app/acme/issue/ENG-123/fix-the-export"},
			want: "ENG-123",
		},
		{
			name: "Linear without a link",
			job:  NewJob{Source: "linear", Origin: "linear", SourceKey: "linear:7f2c1e9a-uuid"},
		},
		{
			name: "an issue number",
			job:  NewJob{Source: "api", Origin: OriginAPI, IssueNumber: 42, SourceURL: "https://github.com/owner/repo/issues/42", SourceKey: "api:issue-42"},
			want: "#42",
		},
		{name: "a prompt", job: NewJob{Source: "api", Origin: OriginAPI, SourceKey: "run:ui-1"}},
		{name: "a schedule", job: NewJob{Source: "schedule:nightly", Origin: OriginSchedule, SourceKey: "schedule:nightly:1"}},
		{
			name: "a tracker's key that names no issue",
			job:  NewJob{Source: "github", Origin: "github", SourceKey: "github:owner/repo"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := openStore(t)
			job := test.job
			if job.Repo == "" {
				job.Repo = "owner/repo"
			}
			job.Title, job.Body, job.Agent, job.CreatedBy = "Title", "Do the work", "default", "alice"
			created, _, err := store.CreateJob(t.Context(), job)
			if err != nil {
				t.Fatal(err)
			}
			got, err := store.IssueRef(t.Context(), created)
			if err != nil || got != test.want {
				t.Fatalf("IssueRef = %q, %v, want %q", got, err, test.want)
			}
		})
	}
}

// An eval job's pull request is closed unmerged, so it names no issue, even one its original
// job worked on.
func TestAnEvalJobNamesNoIssue(t *testing.T) {
	store := openStore(t)
	eval := Job{ID: "j_eval", Source: OriginEval, Origin: OriginEval, Repo: "owner/repo", IssueNumber: 12, Job: jobs.Job{Eval: true}}
	if got, err := store.IssueRef(t.Context(), eval); err != nil || got != "" {
		t.Fatalf("IssueRef = %q, %v", got, err)
	}
}
