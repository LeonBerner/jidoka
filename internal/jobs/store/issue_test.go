package jobstore

import "testing"

// A job's pull request names its issue as the forge and the tracker read a
// closing line, and a job with no issue, or an eval job, names none.
func TestAJobNamesItsIssueTheWayItsForgeAndTrackerReadIt(t *testing.T) {
	for _, test := range []struct {
		name string
		job  NewJob
		want string
	}{
		{
			name: "a GitHub issue in the job's repository",
			job:  NewJob{Source: "github", Origin: "github", Repo: "Owner/Repo", SourceKey: "github:owner/repo#12"},
			want: "#12",
		},
		{
			name: "a GitHub issue in another repository",
			job:  NewJob{Source: "github", Origin: "github", Repo: "owner/repo", SourceKey: "github:owner/tracker#12"},
			want: "owner/tracker#12",
		},
		{
			name: "a Forgejo issue in the job's repository",
			job:  NewJob{Source: "forgejo", Origin: "forgejo", Repo: "codeberg.org/owner/repo", SourceKey: "forgejo:codeberg.org/owner/repo#7"},
			want: "#7",
		},
		{
			name: "a Forgejo issue in another repository",
			job:  NewJob{Source: "forgejo", Origin: "forgejo", Repo: "codeberg.org/owner/repo", SourceKey: "forgejo:codeberg.org/owner/tracker#7"},
			want: "owner/tracker#7",
		},
		{
			name: "a Linear issue",
			job: NewJob{Source: "linear", Origin: "linear", Repo: "owner/repo", SourceKey: "linear:6a1f0c2e-uuid",
				SourceURL: "https://linear.app/acme/issue/ENG-123/fix-the-export"},
			want: "ENG-123",
		},
		{
			name: "a Linear issue whose link names no identifier",
			job:  NewJob{Source: "linear", Origin: "linear", Repo: "owner/repo", SourceKey: "linear:6a1f0c2e-uuid", SourceURL: "https://linear.app/acme"},
		},
		{
			name: "a job started from an issue number",
			job:  NewJob{Source: "api", Origin: OriginAPI, Repo: "owner/repo", IssueNumber: 42, SourceKey: "api:issue-42"},
			want: "#42",
		},
		{name: "a prompt", job: NewJob{Source: "run", Repo: "owner/repo", SourceKey: "run:fix"}},
		{name: "a schedule", job: NewJob{Source: "schedule:audit", Repo: "owner/repo", SourceKey: "schedule:audit:manual:1"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := openStore(t)
			request := test.job
			request.Title, request.Body, request.Agent, request.CreatedBy = "Title", "Do the work", "default", "alice"
			job, created, err := store.CreateJob(t.Context(), request)
			if err != nil || !created {
				t.Fatalf("created = %v, err = %v", created, err)
			}
			got, err := store.Issue(t.Context(), job)
			if err != nil || got != test.want {
				t.Fatalf("issue = %q, %v, want %q", got, err, test.want)
			}
		})
	}
}

func TestAnEvalJobNamesNoIssue(t *testing.T) {
	store, saved := openStoreWithFactory(t)
	original := trackerJob(t, store, "6a1f0c2e-uuid")
	job, created, err := store.CreateJob(t.Context(), evalRequest("eval:hash-1:"+original.ID, original.ID, saved.ForRun("hash-1", []byte("candidate"))))
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	if got, err := store.Issue(t.Context(), job); err != nil || got != "" {
		t.Fatalf("issue = %q, %v", got, err)
	}
}
