package engine_test

import (
	"slices"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// assignFor gives the runner job's next run, without finishing it.
func (s *linkedSetup) assignFor(t *testing.T, job jobstore.Job) *runnerv1.RunRequest {
	t.Helper()
	engine.AdvanceJobs(t, s.eng, job.ID)
	request, err := s.eng.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}})
	if err != nil || request == nil || request.JobID != job.ID {
		t.Fatalf("assign for %s = %+v, %v", job.Repo, request, err)
	}
	return request
}

func repositories(read []runnerv1.ReadRepository) []string {
	var names []string
	for _, each := range read {
		names = append(names, each.Repository)
	}
	return names
}

// The storefront starts when the API's pull request opens. Its run may read the
// home's other project and knows the API job's branch, which is open.
func TestALinkedJobReadsTheBranchOfASiblingWhosePullRequestIsOpen(t *testing.T) {
	s := newLinkedSetup(t)
	parent, err := s.plan(t, runs.Succeeded, runnerv1.LinkedJob{
		Repo: "acme/payments-api", Title: "Return the currency", Prompt: "Add `currency` to GET /prices.",
		OnPR: []runnerv1.LinkedJob{{Repo: "acme/storefront", Title: "Show the currency", Prompt: "Show the currency the API returns."}},
	})
	if err != nil {
		t.Fatal(err)
	}
	api := s.only(t, parent.ID)
	s.finish(t, api, runs.Succeeded, openPR())
	storefront := s.only(t, api.ID)

	request := s.assignFor(t, storefront)
	if names := repositories(request.Read); !slices.Equal(names, []string{"acme/payments-api"}) {
		t.Fatalf("read = %v, want the home's other project", names)
	}
	want := []runnerv1.Sibling{{
		JobID: api.ID, Repository: "acme/payments-api", Title: "Return the currency", State: request.Siblings[0].State,
		PullRequest: 7, PullRequestState: "open", Branch: api.Branch(),
	}}
	if !slices.Equal(request.Siblings, want) {
		t.Fatalf("siblings = %+v, want %+v", request.Siblings, want)
	}
}

// The list is read as a run starts, not when it was queued: the API's pull
// request merged while the storefront waited for a runner, so its branch is no
// longer offered.
func TestASiblingThatMergedWhileTheRunWaitedHasNoBranch(t *testing.T) {
	s := newLinkedSetup(t)
	parent, err := s.plan(t, runs.Succeeded, runnerv1.LinkedJob{
		Repo: "acme/payments-api", Title: "Return the currency", Prompt: "Add `currency` to GET /prices.",
		OnPR: []runnerv1.LinkedJob{{Repo: "acme/storefront", Prompt: "Show the currency the API returns."}},
	})
	if err != nil {
		t.Fatal(err)
	}
	api := s.only(t, parent.ID)
	s.finish(t, api, runs.Succeeded, openPR())
	storefront := s.only(t, api.ID)
	s.merge(t, api, "apimerge")

	request := s.assignFor(t, storefront)
	if len(request.Siblings) != 1 || request.Siblings[0].PullRequestState != "merged" || request.Siblings[0].Branch != "" {
		t.Fatalf("siblings = %+v, want the API job merged, with no branch", request.Siblings)
	}
}
