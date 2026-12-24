package controlplane_test

import (
	"testing"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func startInTheWebApp(t *testing.T, p *planetest.Plane, key string) *jidokav1.Job {
	t.Helper()
	return planetest.Must(t, p.SignIn(t, p.Operator.Token).Jobs.CreateJob, planetest.NewJob(key)).Job
}

func TestAJobStartedWithCurlIsFromTheAPIWithNoLink(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	created := p.StartJob(t, planetest.NewJob("deploy-42"))
	if created.Source != jobstore.OriginAPI || created.SourceUrl != "" {
		t.Fatalf("job = %v", created)
	}
	if got := p.Job(t, created.Id).Job; got.Source != "api" || got.SourceUrl != "" {
		t.Fatalf("job = %v", got)
	}
}

func TestAJobStartedInTheWebAppIsFromTheWeb(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	if created := startInTheWebApp(t, p, "ui-0123"); created.Source != jobstore.OriginWeb || created.SourceUrl != "" {
		t.Fatalf("job = %v", created)
	}
}

func TestAJobFromLinearLinksToItsIssue(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	created, _, err := p.Stores.Jobs.CreateJob(t.Context(), jobstore.NewJob{ActsFor: jobs.ActsForOperator, Source: "linear", Origin: "linear", SourceURL: "https://linear.app/x/issue/ENG-1", Repo: "owner/repo", Title: "Fix", Body: "Fix it", Agent: "default", CreatedBy: "linear", SourceKey: "linear:1"})
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Job(t, created.ID).Job; got.Source != "linear" || got.SourceUrl != "https://linear.app/x/issue/ENG-1" {
		t.Fatalf("job = %v", got)
	}
}

func TestJobListsFilterBySource(t *testing.T) {
	p := planetest.Start(t, planetest.Options{})
	fromAPI := p.StartJob(t, planetest.NewJob("k1"))
	fromWeb := startInTheWebApp(t, p, "ui-k2")

	if jobs := listed(t, p, &jidokav1.ListJobsRequest{Source: "web"}).Jobs; len(jobs) != 1 || jobs[0].Id != fromWeb.Id {
		t.Fatalf("web jobs = %v", jobs)
	}
	if jobs := listed(t, p, &jidokav1.ListJobsRequest{Source: "api"}).Jobs; len(jobs) != 1 || jobs[0].Id != fromAPI.Id {
		t.Fatalf("api jobs = %v", jobs)
	}
	list := listed(t, p, &jidokav1.ListJobsRequest{})
	if len(list.Jobs) != 2 || len(list.Sources) != 2 {
		t.Fatalf("jobs = %v, sources = %v", list.Jobs, list.Sources)
	}
}
