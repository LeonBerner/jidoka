package jobstore

import (
	"testing"

	"github.com/LeonBerner/jidoka/internal/jobs/record"
)

func TestAJobNamesTheIssueItWorksOn(t *testing.T) {
	store, saved := openStoreWithFactory(t)
	tracked := func(source, issue, repo, link string) record.NewJob {
		job := request(source + ":" + issue)
		job.Source, job.Origin, job.Repo, job.SourceURL = source, source, repo, link
		return job
	}
	scheduled := request("schedule:nightly:1")
	scheduled.Source = "schedule:nightly"
	numbered := request("api:issue-12")
	numbered.IssueNumber = 12
	original := createJob(t, store, "original")
	cases := map[string]struct {
		job  record.NewJob
		want string
	}{
		"github issue":               {tracked("github", "owner/repo#12", "owner/repo", "https://github.com/owner/repo/issues/12"), "#12"},
		"github issue in any case":   {tracked("github", "Owner/Repo#12", "owner/repo", ""), "#12"},
		"github issue elsewhere":     {tracked("github", "owner/other#12", "owner/repo", ""), "owner/other#12"},
		"forgejo issue":              {tracked("forgejo", "code.example/owner/repo#7", "code.example/owner/repo", ""), "#7"},
		"forgejo issue elsewhere":    {tracked("forgejo", "code.example/owner/other#7", "code.example/owner/repo", ""), "owner/other#7"},
		"linear issue":               {tracked("linear", "9b2c-uuid", "owner/repo", "https://linear.app/acme/issue/ENG-123/fix-the-thing"), "ENG-123"},
		"linear issue with no link":  {tracked("linear", "4d1e-uuid", "owner/repo", ""), ""},
		"job from an issue number":   {numbered, "#12"},
		"job from a prompt":          {request("api:prompt"), ""},
		"scheduled job":              {scheduled, ""},
		"eval job of an issue's job": {evalRequest("eval:hash-1:"+original.ID, original.ID, saved.ForRun("hash-1", []byte("candidate"))), ""},
		"tracker key with no number": {tracked("github", "owner/repo#x", "owner/repo", ""), ""},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			job, created, err := store.CreateJob(t.Context(), test.job)
			if err != nil || !created {
				t.Fatalf("created = %v, err = %v", created, err)
			}
			got, err := store.IssueRef(t.Context(), job)
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("IssueRef = %q, want %q", got, test.want)
			}
		})
	}
}

func TestALinkedJobsPullRequestNamesTheIssueOfTheJobThatPlannedIt(t *testing.T) {
	store, _ := openStoreWithFactory(t)
	numbered := request("api:issue-12")
	numbered.Repo, numbered.IssueNumber = "acme/home", 12
	planner, created, err := store.CreateJob(t.Context(), numbered)
	if err != nil || !created {
		t.Fatalf("created = %v, err = %v", created, err)
	}
	for repo, want := range map[string]string{"acme/home": "#12", "acme/storefront": "acme/home#12", "code.example/acme/api": "acme/home#12"} {
		got, err := store.IssueRefIn(t.Context(), planner, repo)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("IssueRefIn(%s) = %q, want %q", repo, got, want)
		}
	}
}
