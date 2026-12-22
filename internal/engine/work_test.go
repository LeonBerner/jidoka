package engine

import (
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

func planningPipeline() factory.Pipeline {
	return factory.Pipeline{Name: "plan", Steps: []runnerv1.Step{
		{Name: "plan", Run: "true"},
		{Name: "start-work", Trigger: &runnerv1.Trigger{From: "jobs.json", Pipelines: []string{"default"}, Max: 10}},
	}}
}

func TestAPullRequestOfWorkAcrossRepositoriesNeverClosesItsIssue(t *testing.T) {
	type visibility struct{ home, project bool }
	for name, test := range map[string]struct {
		private     *visibility
		projectRepo string
		wantPartOf  string
		wantLeftOut bool
	}{
		"both public":                        {private: &visibility{}, projectRepo: "acme/storefront", wantPartOf: "acme/home#12"},
		"both private":                       {private: &visibility{home: true, project: true}, projectRepo: "acme/storefront", wantPartOf: "acme/home#12"},
		"a private project of a public home": {private: &visibility{project: true}, projectRepo: "acme/storefront", wantPartOf: "acme/home#12"},
		"a public project of a private home": {private: &visibility{home: true}, projectRepo: "acme/storefront", wantLeftOut: true},
		"a forge that cannot tell":           {projectRepo: "acme/storefront", wantLeftOut: true},
		"the home's own repository":          {projectRepo: "acme/home", wantPartOf: "#12"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEngine(t)
			fake := forgetest.New()
			if test.private != nil {
				fake.SetAccess("acme/home", forge.Access{DefaultBranch: "main", Private: test.private.home})
				fake.SetAccess("acme/storefront", forge.Access{DefaultBranch: "main", Private: test.private.project})
			}
			e.Forges = fake.Forges()
			e.PublicURL = "https://jidoka.example.com/"
			planner := newJob(t, e, jobstore.NewJob{Repo: "acme/home", IssueNumber: 12, Agent: "plan"})
			child := newJob(t, e, jobstore.NewJob{Repo: "acme/storefront", ParentJobID: planner.ID, Source: "trigger", SourceKey: "trigger:1"})
			grandchild := newJob(t, e, jobstore.NewJob{Repo: test.projectRepo, ParentJobID: child.ID, Source: "trigger", SourceKey: "trigger:2"})

			var request runnerv1.RunRequest
			if err := e.withLinks(t.Context(), &request, grandchild, testPipeline()); err != nil {
				t.Fatal(err)
			}
			if request.Issue != "" {
				t.Fatalf("a linked job's issue = %q, want none: its pull request would close the work's issue", request.Issue)
			}
			if test.wantLeftOut && request.PartOf != "" {
				t.Fatalf("part of = %q, want it left out", request.PartOf)
			}
			if !test.wantLeftOut && request.PartOf != test.wantPartOf {
				t.Fatalf("part of = %q, want %q", request.PartOf, test.wantPartOf)
			}
			if want := "https://jidoka.example.com/#/jobs/" + grandchild.ID; request.JobURL != want {
				t.Fatalf("job URL = %q, want %q", request.JobURL, want)
			}
			if want := "https://jidoka.example.com/#/jobs/" + child.ID; request.ParentJobURL != want {
				t.Fatalf("parent job URL = %q, want %q", request.ParentJobURL, want)
			}

			var planned runnerv1.RunRequest
			if err := e.withLinks(t.Context(), &planned, planner, planningPipeline()); err != nil {
				t.Fatal(err)
			}
			if planned.Issue != "" || planned.PartOf != "#12" || planned.ParentJobURL != "" {
				t.Fatalf("planning job's links = issue %q, part of %q, parent %q", planned.Issue, planned.PartOf, planned.ParentJobURL)
			}
		})
	}
}

func TestAnEvalJobGetsNoLinkToItself(t *testing.T) {
	e := newEngine(t)
	e.PublicURL = "https://jidoka.example.com"
	replay := newJob(t, e, jobstore.NewJob{Repo: "acme/home"})
	replay.ReplayOf = "j_original"
	var request runnerv1.RunRequest
	if err := e.withLinks(t.Context(), &request, replay, testPipeline()); err != nil || request.JobURL != "" {
		t.Fatalf("job URL = %q, err = %v; want none, so the pull request says nothing of the eval", request.JobURL, err)
	}
}

func TestAJobThatPlansNothingClosesItsIssue(t *testing.T) {
	e := newEngine(t)
	job := newJob(t, e, jobstore.NewJob{Repo: "acme/home", IssueNumber: 12})
	var request runnerv1.RunRequest
	if err := e.withLinks(t.Context(), &request, job, testPipeline()); err != nil {
		t.Fatal(err)
	}
	if request.Issue != "#12" || request.PartOf != "" || request.ParentJobURL != "" {
		t.Fatalf("links = issue %q, part of %q, parent %q", request.Issue, request.PartOf, request.ParentJobURL)
	}
}
