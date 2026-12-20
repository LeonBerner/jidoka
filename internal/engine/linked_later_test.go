package engine_test

import (
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/forge"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// finish runs the linked job's next run, which ends as status with pr as its
// pull request.
func (s *linkedSetup) finish(t *testing.T, job jobstore.Job, status runs.State, pr *forge.PR) {
	t.Helper()
	ctx := t.Context()
	s.forge.SetPR(job.Repo, job.Branch(), pr)
	engine.AdvanceJobs(t, s.eng, job.ID)
	request, err := s.eng.Assign(ctx, "runner-1", runnerv1.Hello{Harnesses: []string{runnerv1.StepsHarness}})
	if err != nil || request == nil || request.JobID != job.ID {
		t.Fatalf("assign for %s = %+v, %v", job.Repo, request, err)
	}
	completion := runnerv1.Completion{State: string(status), Report: &runnerv1.Report{Outcome: runnerv1.OutcomePRReady, Summary: "Opened a pull request."}}
	if status == runs.Failed {
		completion.Report = &runnerv1.Report{Outcome: runnerv1.OutcomeFailed, Summary: "The tests fail."}
	}
	if err := s.eng.Complete(ctx, request.RunID, completion); err != nil {
		t.Fatal(err)
	}
}

// merge merges the job's pull request on the forge, and lets the engine see it.
func (s *linkedSetup) merge(t *testing.T, job jobstore.Job, sha string) {
	t.Helper()
	s.forge.SetPR(job.Repo, job.Branch(), &forge.PR{Number: 7, Merged: true, MergeSHA: sha, ChangedAt: s.clock.UTC()})
	engine.AdvanceJobs(t, s.eng, job.ID)
}

func (s *linkedSetup) only(t *testing.T, parentID string) jobstore.Job {
	t.Helper()
	children := s.children(t, parentID)
	if len(children) != 1 {
		t.Fatalf("children of %s = %+v, want 1", parentID, children)
	}
	return children[0]
}

func openPR() *forge.PR { return &forge.PR{Number: 7, OpenedAt: time.Now().UTC()} }

// The plan lists a chain: the API, then the storefront once the API merged,
// then the home's docs once the storefront merged. The control plane restarts
// between the two merges, and the chain goes on.
func TestAChainOfThreeStartsEachJobWhenTheOneBeforeMerges(t *testing.T) {
	s := newLinkedSetup(t)
	parent, err := s.plan(t, runs.Succeeded, runnerv1.LinkedJob{
		Repo: "acme/payments-api", Prompt: "Add `currency` to GET /prices.",
		OnMerge: []runnerv1.LinkedJob{{
			Repo: "acme/storefront", Title: "Show the currency", Prompt: "Show the currency the API now returns.",
			OnMerge: []runnerv1.LinkedJob{{Repo: "acme/home", Prompt: "Document the currency field."}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	api := s.only(t, parent.ID)
	if api.Repo != "acme/payments-api" || len(api.Later.OnMerge) != 1 || len(api.Later.OnMerge[0].Later.OnMerge) != 1 {
		t.Fatalf("api job = %+v", api)
	}

	s.finish(t, api, runs.Succeeded, openPR())
	if children := s.children(t, api.ID); len(children) != 0 {
		t.Fatalf("the storefront started before the API merged: %+v", children)
	}
	s.merge(t, api, "apimerge")
	storefront := s.only(t, api.ID)
	if storefront.Repo != "acme/storefront" || storefront.Title != "Show the currency" || storefront.MergeSHA != "apimerge" || storefront.ParentJobID != api.ID {
		t.Fatalf("storefront job = %+v", storefront)
	}
	if entries, err := s.store.Entries(t.Context(), storefront.ID); err != nil || entries[0].Body != "Show the currency the API now returns." {
		t.Fatalf("storefront prompt = %+v, %v", entries, err)
	}

	s.restart()
	s.finish(t, storefront, runs.Succeeded, openPR())
	s.merge(t, storefront, "storefrontmerge")
	docs := s.only(t, storefront.ID)
	if docs.Repo != "acme/home" || docs.MergeSHA != "storefrontmerge" || !docs.Later.IsZero() {
		t.Fatalf("docs job = %+v", docs)
	}

	// A second look at a merged pull request starts nothing more.
	engine.AdvanceJobs(t, s.eng, api.ID)
	if children := s.children(t, api.ID); len(children) != 1 {
		t.Fatalf("children of the API job = %+v", children)
	}
}

// A job in the middle of the chain that fails, or is cancelled, starts nothing
// after it.
func TestTheJobsAfterOneThatFailsNeverStart(t *testing.T) {
	plan := runnerv1.LinkedJob{
		Repo: "acme/payments-api", Prompt: "Add currency.",
		OnMerge: []runnerv1.LinkedJob{{
			Repo: "acme/storefront", Prompt: "Show it.",
			OnMerge: []runnerv1.LinkedJob{{Repo: "acme/home", Prompt: "Document it."}},
		}},
	}
	for name, end := range map[string]func(*linkedSetup, *testing.T, jobstore.Job){
		"it fails": func(s *linkedSetup, t *testing.T, job jobstore.Job) {
			s.finish(t, job, runs.Failed, nil)
		},
		"it is cancelled with its pull request open": func(s *linkedSetup, t *testing.T, job jobstore.Job) {
			s.finish(t, job, runs.Succeeded, openPR())
			if _, err := s.store.Cancel(t.Context(), job.ID, "alice"); err != nil {
				t.Fatal(err)
			}
			s.merge(t, job, "latermerge")
		},
		"its pull request closes": func(s *linkedSetup, t *testing.T, job jobstore.Job) {
			s.finish(t, job, runs.Succeeded, openPR())
			s.forge.SetPR(job.Repo, job.Branch(), &forge.PR{Number: 7, Closed: true, ChangedAt: s.clock.UTC()})
			engine.AdvanceJobs(t, s.eng, job.ID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newLinkedSetup(t)
			parent, err := s.plan(t, runs.Succeeded, plan)
			if err != nil {
				t.Fatal(err)
			}
			api := s.only(t, parent.ID)
			s.finish(t, api, runs.Succeeded, openPR())
			s.merge(t, api, "apimerge")
			storefront := s.only(t, api.ID)
			end(s, t, storefront)
			if children := s.children(t, storefront.ID); len(children) != 0 {
				t.Fatalf("jobs after it started: %+v", children)
			}
		})
	}
}

// A job under on_pr starts when the pull request above it opens. It starts
// once, no matter how many runs end with it open, and never if none does.
func TestAJobUnderOnPRStartsWhenThePullRequestOpens(t *testing.T) {
	s := newLinkedSetup(t)
	parent, err := s.plan(t, runs.Succeeded, runnerv1.LinkedJob{
		Repo: "acme/payments-api", Prompt: "Add currency.",
		OnPR:    []runnerv1.LinkedJob{{Repo: "acme/storefront", Prompt: "Show it, against the API's branch."}},
		OnMerge: []runnerv1.LinkedJob{{Repo: "acme/home", Prompt: "Document it."}},
	})
	if err != nil {
		t.Fatal(err)
	}
	api := s.only(t, parent.ID)

	s.finish(t, api, runs.Failed, nil)
	if children := s.children(t, api.ID); len(children) != 0 {
		t.Fatalf("a run that opened no pull request started %+v", children)
	}
	if _, err := s.store.Rerun(t.Context(), api.ID, "alice", ""); err != nil {
		t.Fatal(err)
	}
	s.finish(t, api, runs.Succeeded, openPR())
	storefront := s.only(t, api.ID)
	if storefront.Repo != "acme/storefront" || storefront.MergeSHA != "" {
		t.Fatalf("storefront job = %+v", storefront)
	}
	if key, err := s.store.RequestKey(t.Context(), storefront.ID); err != nil || !strings.HasPrefix(key, "on_pr:"+api.ID+":") {
		t.Fatalf("storefront key = %q, %v", key, err)
	}

	s.merge(t, api, "apimerge")
	children := s.children(t, api.ID)
	if len(children) != 2 || children[0].Repo != "acme/home" || children[0].MergeSHA != "apimerge" || children[1].ID != storefront.ID {
		t.Fatalf("children after the merge = %+v", children)
	}
}

// A job that starts later is checked against the home again. A project taken
// out of it since the plan starts nothing, and the jobs beside it still start.
func TestAJobThatStartsLaterIsCheckedAgainstTheHomeWhenItStarts(t *testing.T) {
	s := newLinkedSetup(t)
	parent, err := s.plan(t, runs.Succeeded, runnerv1.LinkedJob{
		Repo: "acme/payments-api", Prompt: "Add currency.",
		OnMerge: []runnerv1.LinkedJob{{Repo: "acme/storefront", Prompt: "Show it."}, {Repo: "acme/home", Prompt: "Document it."}},
	})
	if err != nil {
		t.Fatal(err)
	}
	api := s.only(t, parent.ID)
	s.finish(t, api, runs.Succeeded, openPR())
	s.projects = []string{"acme/payments-api"}
	s.merge(t, api, "apimerge")
	if docs := s.only(t, api.ID); docs.Repo != "acme/home" {
		t.Fatalf("child = %+v, want only the home's", docs)
	}
}
