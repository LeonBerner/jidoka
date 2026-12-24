package engine_test

import (
	"testing"

	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func TestARunCarriesTheIssueItsJobWorksOn(t *testing.T) {
	tracked := func(source, issue, repo, link string) jobstore.NewJob {
		return jobstore.NewJob{Source: source, Origin: source, Repo: repo, SourceURL: link, SourceKey: source + ":" + issue}
	}
	numbered := jobstore.NewJob{Source: "api", Repo: "owner/repo", IssueNumber: 12, SourceKey: "api:issue-12"}
	for name, test := range map[string]struct {
		job  jobstore.NewJob
		want string
	}{
		"github issue":  {tracked("github", "owner/repo#12", "owner/repo", "https://github.com/owner/repo/issues/12"), "#12"},
		"forgejo issue": {tracked("forgejo", "code.example/owner/repo#7", "code.example/owner/repo", "https://code.example/owner/repo/issues/7"), "#7"},
		"linear issue":  {tracked("linear", "0b9f-uuid", "owner/repo", "https://linear.app/acme/issue/ENG-123/fix-it"), "ENG-123"},
		"issue number":  {numbered, "#12"},
		"prompt":        {jobstore.NewJob{Source: "run", Repo: "owner/repo", SourceKey: "run:prompt"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEngine(t)
			job := test.job
			job.Title, job.Body, job.Agent, job.CreatedBy = "Title", "Do the work", "default", "alice"
			if _, created, err := e.Store.CreateJob(t.Context(), job); err != nil || !created {
				t.Fatalf("created = %v, err = %v", created, err)
			}
			if got := assignRun(t, e).Issue; got != test.want {
				t.Fatalf("run's issue = %q, want %q", got, test.want)
			}
		})
	}
}
