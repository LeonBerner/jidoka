package jobstore

import "testing"

// Each job names its issue the way the forge or tracker links a pull request
// to it, and a job with no issue, or an eval job, names none.
func TestIssueRefNamesTheIssueTheJobWorksOn(t *testing.T) {
	store, saved := openStoreWithFactory(t)
	for _, test := range []struct {
		name string
		job  func() NewJob
		want string
	}{
		{name: "github issue in its own repository", want: "#12", job: func() NewJob {
			job := request("github:owner/repo#12")
			job.Source, job.Origin = "github", "github"
			return job
		}},
		{name: "github issue in another repository", want: "other/tracker#12", job: func() NewJob {
			job := request("github:other/tracker#12")
			job.Source, job.Origin = "github", "github"
			return job
		}},
		{name: "forgejo issue", want: "#7", job: func() NewJob {
			job := request("forgejo:git.example.com/owner/repo#7")
			job.Source, job.Origin, job.Repo = "forgejo", "forgejo", "git.example.com/owner/repo"
			return job
		}},
		{name: "linear issue", want: "ENG-123", job: func() NewJob {
			job := request("linear:9f1c2d")
			job.Source, job.Origin, job.SourceURL = "linear", "linear", "https://linear.app/acme/issue/ENG-123/fix-the-export"
			return job
		}},
		{name: "linear issue without a link", want: "", job: func() NewJob {
			job := request("linear:9f1c2e")
			job.Source, job.Origin = "linear", "linear"
			return job
		}},
		{name: "job started from an issue number", want: "#34", job: func() NewJob {
			job := request("api:issue-34")
			job.IssueNumber = 34
			return job
		}},
		{name: "prompt job", want: "", job: func() NewJob { return request("api:prompt") }},
		{name: "schedule job", want: "", job: func() NewJob {
			job := request("schedule:nightly:1")
			job.Source = "schedule:nightly"
			return job
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			job, _, err := store.CreateJob(t.Context(), test.job())
			if err != nil {
				t.Fatal(err)
			}
			got, err := store.IssueRef(t.Context(), reload(t, store, job.ID))
			if err != nil || got != test.want {
				t.Fatalf("issue = %q, %v, want %q", got, err, test.want)
			}
		})
	}

	t.Run("eval job", func(t *testing.T) {
		original, _, err := store.CreateJob(t.Context(), request("api:original"))
		if err != nil {
			t.Fatal(err)
		}
		job, _, err := store.CreateJob(t.Context(), evalRequest("eval:hash-1:"+original.ID, original.ID, saved.ForRun("hash-1", []byte("candidate"))))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := store.IssueRef(t.Context(), reload(t, store, job.ID)); err != nil || got != "" {
			t.Fatalf("issue = %q, %v, want none", got, err)
		}
	})
}
