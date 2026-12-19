package engine_test

import (
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/runs"
)

// issueComments are the comments on issue 12 of acme/home that say the work
// is done, after every owed message is sent.
func (s *linkedSetup) issueComments(t *testing.T) []forgetest.Comment {
	t.Helper()
	for range 3 {
		if err := s.eng.Deliver(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	var found []forgetest.Comment
	for _, comment := range s.forge.Comments() {
		if comment.Repo == "acme/home" && comment.Number == 12 && strings.Contains(comment.Body, "of this work") {
			found = append(found, comment)
		}
	}
	return found
}

func (s *linkedSetup) mergeAs(t *testing.T, job jobstore.Job, number int) {
	t.Helper()
	s.finish(t, job, runs.Succeeded, &forge.PR{Number: number, OpenedAt: s.clock.UTC()})
	s.forge.SetPR(job.Repo, job.Branch(), &forge.PR{Number: number, Merged: true, MergeSHA: "merge", ChangedAt: s.clock.UTC()})
	engine.AdvanceJobs(t, s.eng, job.ID)
}

// The issue in the home hears once, after the last of the work's pull
// requests merged, and stays open for a person to close.
func TestTheLastMergeOfTheWorkCommentsOnItsIssueOnce(t *testing.T) {
	s := newLinkedSetup(t)
	s.issue = 12
	for _, repo := range []string{"acme/home", "acme/payments-api", "acme/storefront"} {
		s.forge.SetAccess(repo, forge.Access{DefaultBranch: "main"})
	}
	parent, err := s.plan(t, runs.Succeeded,
		runnerv1.LinkedJob{Repo: "acme/payments-api", Title: "Return the currency", Prompt: "Add `currency` to GET /prices.",
			OnMerge: []runnerv1.LinkedJob{{Repo: "acme/home", Title: "Document the currency", Prompt: "Document it."}}},
		runnerv1.LinkedJob{Repo: "acme/storefront", Title: "Show the currency", Prompt: "Show the currency next to each price."},
	)
	if err != nil {
		t.Fatal(err)
	}
	if parent.IssueNumber != 12 {
		t.Fatalf("parent = %+v", parent)
	}
	children := s.children(t, parent.ID)
	if len(children) != 2 {
		t.Fatalf("children = %+v", children)
	}
	payments, storefront := children[0], children[1]

	s.mergeAs(t, storefront, 31)
	if comments := s.issueComments(t); len(comments) != 0 {
		t.Fatalf("one of three merged, and the issue heard %+v", comments)
	}
	s.mergeAs(t, payments, 32)
	if comments := s.issueComments(t); len(comments) != 0 {
		t.Fatalf("two of three merged, with the docs job still to start, and the issue heard %+v", comments)
	}
	docs := s.only(t, payments.ID)
	s.mergeAs(t, docs, 5)
	comments := s.issueComments(t)
	if len(comments) != 1 {
		t.Fatalf("the issue heard %d comments, want 1: %+v", len(comments), comments)
	}
	body := comments[0].Body
	for _, want := range []string{"All 3 pull requests of this work have merged", "acme/storefront#31", "Show the currency", "acme/payments-api#32", "acme/home#5", "close it when nothing is missing"} {
		if !strings.Contains(body, want) {
			t.Fatalf("comment lacks %q:\n%s", want, body)
		}
	}

	// A second look at a merged pull request owes nothing more.
	engine.AdvanceJobs(t, s.eng, docs.ID)
	engine.AdvanceJobs(t, s.eng, storefront.ID)
	if comments := s.issueComments(t); len(comments) != 1 {
		t.Fatalf("the issue heard %d comments", len(comments))
	}
}

// A public issue only counts the pull requests in repositories that are not
// public.
func TestAPublicIssueDoesNotNameAPrivateProjectsPullRequest(t *testing.T) {
	s := newLinkedSetup(t)
	s.issue = 12
	s.forge.SetAccess("acme/home", forge.Access{DefaultBranch: "main"})
	s.forge.SetAccess("acme/storefront", forge.Access{DefaultBranch: "main"})
	s.forge.SetAccess("acme/payments-api", forge.Access{DefaultBranch: "main", Private: true})
	parent, err := s.plan(t, runs.Succeeded,
		runnerv1.LinkedJob{Repo: "acme/payments-api", Title: "Return the currency", Prompt: "Add it."},
		runnerv1.LinkedJob{Repo: "acme/storefront", Title: "Show the currency", Prompt: "Show it."},
	)
	if err != nil {
		t.Fatal(err)
	}
	children := s.children(t, parent.ID)
	s.mergeAs(t, children[0], 32)
	s.mergeAs(t, children[1], 31)
	comments := s.issueComments(t)
	if len(comments) != 1 {
		t.Fatalf("comments = %+v", comments)
	}
	body := comments[0].Body
	if strings.Contains(body, "payments-api") || strings.Contains(body, "Return the currency") || !strings.Contains(body, "1 in repositories that are not public") || !strings.Contains(body, "acme/storefront#31") {
		t.Fatalf("comment:\n%s", body)
	}
}

// Work with a job that failed is not done, so the issue hears nothing.
func TestWorkWithAFailedJobDoesNotComment(t *testing.T) {
	s := newLinkedSetup(t)
	s.issue = 12
	parent, err := s.plan(t, runs.Succeeded,
		runnerv1.LinkedJob{Repo: "acme/payments-api", Prompt: "Add it."},
		runnerv1.LinkedJob{Repo: "acme/storefront", Prompt: "Show it."},
	)
	if err != nil {
		t.Fatal(err)
	}
	children := s.children(t, parent.ID)
	s.finish(t, children[0], runs.Failed, nil)
	s.mergeAs(t, children[1], 31)
	if comments := s.issueComments(t); len(comments) != 0 {
		t.Fatalf("comments = %+v", comments)
	}
}
