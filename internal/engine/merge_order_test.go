package engine_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/engine"
	"github.com/LeonBerner/jidoka/internal/engine/enginetest"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// orderSetup is an API job with its pull request open, and a storefront job
// that it started, handed over to merge once its checks pass.
type orderSetup struct {
	e        *engine.Engine
	pull     *forgetest.Pull
	parent   jobstore.Job
	child    jobstore.Job
	parentPR forge.PR
	woken    []string
}

func newOrderSetup(t *testing.T, startedOn string) *orderSetup {
	t.Helper()
	e := newMergingEngine(t)
	plain := testPipeline()
	plain.Name = "plain"
	factoryOf(e).Pipelines["plain"] = plain
	setAutoMerge(e, "owner/repo", true)
	s := &orderSetup{e: e, parentPR: forge.PR{Number: 7}}
	e.JobChanged = func(id string) { s.woken = append(s.woken, id) }
	fake := fakeForge(e)
	fake.FindPRFunc = func(_ context.Context, repo forge.RepoRef, _, _ string) (*forge.PR, error) {
		if repo.String() == "owner/api" {
			pr := s.parentPR
			return &pr, nil
		}
		return &forge.PR{Number: 42}, nil
	}
	s.pull = &forgetest.Pull{
		PR:     forge.PullRequest{Number: 42, URL: "https://github.com/owner/repo/pull/42", State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"},
		Checks: []forge.Check{{Name: "test", State: forge.CheckPending}},
	}
	fake.SetPull("owner/repo", s.pull)

	s.parent = newJob(t, e, jobstore.NewJob{Repo: "owner/api", Title: "Add currency", Agent: "plain"})
	complete(t, e, assignRun(t, e).RunID, succeed(runnerv1.OutcomePRReady, "Opened a pull request."))
	if got := jobOf(t, e, s.parent.ID); got.State != jobs.PRReady || got.PRNumber != 7 {
		t.Fatalf("the API job = %+v, want it in review with pull request #7", got)
	}
	s.child = newJob(t, e, jobstore.NewJob{
		Title: "Show the currency", ParentJobID: s.parent.ID, SourceKey: startedOn + ":" + s.parent.ID + ":later:0",
	})
	completion := succeed(runnerv1.OutcomeNoChange, "Merges once its checks pass.")
	completion.Ship = &runnerv1.Ship{Verdict: runnerv1.ReviewAccepted, Head: "sha1"}
	handOver(t, e, assignRun(t, e), completion)
	s.pull.Looks = 0
	return s
}

func (s *orderSetup) look(t *testing.T) jobstore.Job {
	t.Helper()
	if _, err := s.e.Advance(t.Context(), s.child.ID); err != nil {
		t.Fatal(err)
	}
	return jobOf(t, s.e, s.child.ID)
}

func (s *orderSetup) checksPass() {
	s.pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
}

func (s *orderSetup) parentMerges(t *testing.T) {
	t.Helper()
	s.parentPR = forge.PR{Number: 7, Merged: true, MergeSHA: "apimerge"}
	if _, err := s.e.Advance(t.Context(), s.parent.ID); err != nil {
		t.Fatal(err)
	}
	if got := jobOf(t, s.e, s.parent.ID); got.State != jobs.Done || got.PRState != jobs.PRMerged {
		t.Fatalf("the API job = %+v, want it merged", got)
	}
}

func (s *orderSetup) waits(t *testing.T) {
	t.Helper()
	s.checksPass()
	got := s.look(t)
	if got.State != jobs.PRReady || got.Shipping == "" || got.AwaitsMerge != s.parent.ID || len(s.pull.Merged) != 0 {
		t.Fatalf("%s: a job started on_pr merged before the job that started it, or did not wait: job = %+v, merged %v, want it to wait for %s", mergeRule, got, s.pull.Merged, s.parent.ID)
	}
	if got.HoldsPlace {
		t.Fatal("a job that waits for another job's merge holds a place")
	}
	if last := lastMessage(t, s.e, s.child.ID); last != "Checks passed. The merge waits for job "+s.parent.ID+", which started this job, to merge first." {
		t.Fatalf("message = %q", last)
	}
}

func TestMergeRuleALinkedJobStartedOnPRMergesOnlyAfterTheJobThatStartedIt(t *testing.T) {
	s := newOrderSetup(t, "on_pr")
	s.waits(t)

	looks := s.pull.Looks
	if got := s.look(t); got.AwaitsMerge != s.parent.ID || s.pull.Looks != looks {
		t.Fatalf("job = %+v after %d more looks at its checks, want it to wait without a look", got, s.pull.Looks-looks)
	}

	s.parentMerges(t)
	if !slices.Contains(s.woken, s.child.ID) {
		t.Fatalf("woken %v, want the API job's merge to wake %s", s.woken, s.child.ID)
	}
	got := s.look(t)
	if got.State != jobs.Done || got.AwaitsMerge != "" || !slices.Equal(s.pull.Merged, []string{"sha1"}) {
		t.Fatalf("job = %+v, merged %v, want it merged at sha1", got, s.pull.Merged)
	}
	if last := lastMessage(t, s.e, s.child.ID); !strings.HasPrefix(last, "Job "+s.parent.ID+" merged first") {
		t.Fatalf("message = %q", last)
	}
}

func TestALinkedJobStartedOnPRMergesAtOnceWhenTheJobThatStartedItMergedFirst(t *testing.T) {
	s := newOrderSetup(t, "on_pr")
	s.parentMerges(t)
	s.checksPass()
	if got := s.look(t); got.State != jobs.Done || len(s.pull.Merged) != 1 {
		t.Fatalf("job = %+v, merged %v, want it merged", got, s.pull.Merged)
	}
}

func TestAJobStartedOnPRFailsWhenTheJobThatStartedItCannotMerge(t *testing.T) {
	for name, c := range map[string]struct {
		end  func(*orderSetup, *testing.T)
		says string
	}{
		"its pull request closes without merging": {func(s *orderSetup, t *testing.T) {
			s.parentPR = forge.PR{Number: 7, Closed: true}
			if _, err := s.e.Advance(t.Context(), s.parent.ID); err != nil {
				t.Fatal(err)
			}
		}, "closed pull request #7 without merging it"},
		"it is cancelled": {func(s *orderSetup, t *testing.T) {
			if _, err := s.e.Store.Cancel(t.Context(), s.parent.ID, "alice"); err != nil {
				t.Fatal(err)
			}
		}, "was cancelled"},
	} {
		for _, waiting := range []bool{false, true} {
			label := name + ", before this job's checks pass"
			if waiting {
				label = name + ", while this job waits"
			}
			t.Run(label, func(t *testing.T) {
				s := newOrderSetup(t, "on_pr")
				if waiting {
					s.waits(t)
				}
				c.end(s, t)
				s.checksPass()
				got := s.look(t)
				if got.State != jobs.Failed || got.PRState != jobs.PROpen || got.Shipping != "" || got.AwaitsMerge != "" || len(s.pull.Merged) != 0 {
					t.Fatalf("job = %+v, merged %v, want it failed with its pull request open", got, s.pull.Merged)
				}
				want := "Left open: job " + s.parent.ID + ", which started this job, " + c.says
				if last := lastMessage(t, s.e, s.child.ID); !strings.HasPrefix(last, want) || !strings.HasSuffix(last, "https://github.com/owner/repo/pull/42") {
					t.Fatalf("message = %q, want it to start %q and link the pull request", last, want)
				}
			})
		}
	}
}

func TestAWaitForAnotherJobsMergeOutlivesARestart(t *testing.T) {
	s := newOrderSetup(t, "on_pr")
	s.waits(t)

	restarted := enginetest.New(t, s.e.Options)
	restarted.JobChanged = s.e.JobChanged
	s.e = restarted
	looks := s.pull.Looks
	if got := s.look(t); got.AwaitsMerge != s.parent.ID || len(s.pull.Merged) != 0 || s.pull.Looks != looks {
		t.Fatalf("job = %+v, merged %v, after a restart, want it still waiting", got, s.pull.Merged)
	}
	s.parentMerges(t)
	if got := s.look(t); got.State != jobs.Done || len(s.pull.Merged) != 1 {
		t.Fatalf("job = %+v, merged %v, want it merged after the restart", got, s.pull.Merged)
	}
}

func TestOnlyAJobStartedOnPRWaitsForTheJobThatStartedIt(t *testing.T) {
	s := newOrderSetup(t, "on_merge")
	s.checksPass()
	if got := s.look(t); got.State != jobs.Done || got.AwaitsMerge != "" || len(s.pull.Merged) != 1 {
		t.Fatalf("job = %+v, merged %v, want a job no on_pr entry started to merge at once", got, s.pull.Merged)
	}
}

func TestAJobThatWaitsForAnotherJobsMergeIsLeftOpenWhenAutoMergeTurnsOff(t *testing.T) {
	s := newOrderSetup(t, "on_pr")
	s.waits(t)
	setAutoMerge(s.e, "owner/repo", false)
	got := s.look(t)
	if got.State != jobs.PRReady || got.Shipping != "" || got.AwaitsMerge != "" || len(s.pull.Merged) != 0 {
		t.Fatalf("job = %+v, merged %v, want it left open for a person", got, s.pull.Merged)
	}
	if last := lastMessage(t, s.e, s.child.ID); strings.Contains(last, "merged first") {
		t.Fatalf("message = %q, which says the other job merged", last)
	}
}
