package controlplane

import (
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// signedInRun starts a job the way the web app does: with the session cookie,
// not an Authorization header.
func (f *fixture) signedInRun(t *testing.T, key string) *jidokav1.Job {
	t.Helper()
	f.connect(t)
	cookie := f.signInCookie(t, f.token)
	request := connect.NewRequest(promptJob(key))
	request.Header().Set("Cookie", cookie.String())
	response, err := f.jobClient().CreateJob(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg.Job
}

func TestAJobStartedWithCurlIsFromTheAPIWithNoLink(t *testing.T) {
	f := newFixture(t)
	created := f.run(t, "deploy-42")
	if created.Source != jobstore.OriginAPI || created.SourceUrl != "" {
		t.Fatalf("job = %v", created)
	}
	if got := f.getJob(t, created.Id); got.Source != "api" || got.SourceUrl != "" {
		t.Fatalf("job = %v", got)
	}
}

func TestAJobStartedInTheWebAppIsFromTheWeb(t *testing.T) {
	f := newFixture(t)
	if created := f.signedInRun(t, "ui-0123"); created.Source != jobstore.OriginWeb || created.SourceUrl != "" {
		t.Fatalf("job = %v", created)
	}
}

func TestAJobFromLinearLinksToItsIssue(t *testing.T) {
	f := newFixture(t)
	created, _, err := f.store.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "linear", Origin: "linear", SourceURL: "https://linear.app/x/issue/ENG-1", Repo: "owner/repo", Title: "Fix", Body: "Fix it", Agent: "default", CreatedBy: "linear", SourceKey: "linear:1"})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.getJob(t, created.ID); got.Source != "linear" || got.SourceUrl != "https://linear.app/x/issue/ENG-1" {
		t.Fatalf("job = %v", got)
	}
}

func TestJobListsFilterBySource(t *testing.T) {
	f := newFixture(t)
	fromAPI := f.run(t, "k1")
	fromWeb := f.signedInRun(t, "ui-k2")

	if jobs := f.jobList(t, &jidokav1.ListJobsRequest{Source: "web"}).Jobs; len(jobs) != 1 || jobs[0].Id != fromWeb.Id {
		t.Fatalf("web jobs = %v", jobs)
	}
	if jobs := f.jobList(t, &jidokav1.ListJobsRequest{Source: "api"}).Jobs; len(jobs) != 1 || jobs[0].Id != fromAPI.Id {
		t.Fatalf("api jobs = %v", jobs)
	}
	list := f.jobList(t, &jidokav1.ListJobsRequest{})
	if len(list.Jobs) != 2 || len(list.Sources) != 2 {
		t.Fatalf("jobs = %v, sources = %v", list.Jobs, list.Sources)
	}
}
