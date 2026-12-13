package jobstore

import "testing"

// A job's issue is named the way its pull request's body can close it: "#12"
// in the job's own repository, owner/repo#12 in another one on the same forge,
// and the tracker's identifier for Linear. A job with no issue names none.
func TestIssueRefNamesTheJobsIssue(t *testing.T) {
	store := openStore(t)
	for _, test := range []struct {
		name string
		job  func(NewJob) NewJob
		want string
	}{
		{name: "prompt", job: func(job NewJob) NewJob { return job }},
		{name: "issue number", want: "#12", job: func(job NewJob) NewJob { job.IssueNumber = 12; return job }},
		{name: "github issue", want: "#12", job: func(job NewJob) NewJob {
			job.Source, job.Origin, job.SourceKey = "github", "github", "github:Owner/Repo#12"
			return job
		}},
		{name: "github issue in another repository", want: "owner/other#12", job: func(job NewJob) NewJob {
			job.Source, job.Origin, job.SourceKey = "github", "github", "github:owner/other#12"
			return job
		}},
		{name: "forgejo issue", want: "#7", job: func(job NewJob) NewJob {
			job.Source, job.Origin, job.Repo, job.SourceKey = "forgejo", "forgejo", "forgejo.test/owner/app", "forgejo:forgejo.test/owner/app#7"
			return job
		}},
		{name: "forgejo issue on another forge", job: func(job NewJob) NewJob {
			job.Source, job.Origin, job.Repo, job.SourceKey = "forgejo", "forgejo", "forgejo.test/owner/app", "forgejo:other.test/owner/app#7"
			return job
		}},
		{name: "linear issue", want: "ENG-123", job: func(job NewJob) NewJob {
			job.Source, job.Origin, job.SourceKey = "linear", "linear", "linear:9f1c2b"
			job.SourceURL = "https://linear.app/acme/issue/ENG-123/fix-the-export"
			return job
		}},
		{name: "linear issue with no link", job: func(job NewJob) NewJob {
			job.Source, job.Origin, job.SourceKey = "linear", "linear", "linear:9f1c2b-nolink"
			return job
		}},
		{name: "schedule", job: func(job NewJob) NewJob {
			job.Source, job.SourceKey = "schedule:nightly", "schedule:nightly:1"
			return job
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			created, _, err := store.CreateJob(t.Context(), test.job(request("api:"+test.name)))
			if err != nil {
				t.Fatal(err)
			}
			if got, err := store.IssueRef(t.Context(), reload(t, store, created.ID)); err != nil || got != test.want {
				t.Fatalf("IssueRef = %q, %v, want %q", got, err, test.want)
			}
		})
	}
}

// An eval job replays another job's work, and its pull request is closed
// unmerged, so it names no issue even when the job it replays has one.
func TestIssueRefOfAnEvalJobIsEmpty(t *testing.T) {
	job := Job{Source: OriginEval, Origin: OriginEval, Repo: "owner/repo", IssueNumber: 12}
	if got := issueRef(job, "github:owner/repo#12"); got != "" {
		t.Fatalf("issueRef = %q", got)
	}
}
