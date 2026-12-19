package jobstore

import (
	"maps"
	"reflect"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/jobs"
	"github.com/LeonBerner/jidoka/internal/jobs/jobstest"
	"github.com/LeonBerner/jidoka/internal/runs"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
)

func TestParentJobIDMergeSHAAndChildJobs(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()

	parent, created, err := store.CreateJob(ctx, NewJob{
		Source:    "run",
		Origin:    OriginAPI,
		Repo:      "owner/repo",
		Title:     "Ship feature",
		Body:      "Ship feature",
		Agent:     "feature",
		CreatedBy: "alice",
		SourceKey: "run:parent-1",
	})
	if err != nil || !created {
		t.Fatalf("create parent: created=%v err=%v", created, err)
	}

	child1, created, err := store.CreateJob(ctx, NewJob{
		Source:      "trigger",
		Origin:      OriginTrigger,
		Repo:        "owner/repo",
		Title:       "Ship feature",
		Body:        "Ship feature",
		Agent:       "gpu-tests",
		ParentJobID: parent.ID,
		CreatedBy:   "trigger",
		SourceKey:   "trigger:run_1:start-tests",
	})
	if err != nil || !created {
		t.Fatalf("create child1: created=%v err=%v", created, err)
	}
	if child1.Origin != OriginTrigger || child1.ParentJobID != parent.ID || child1.MergeSHA != "" {
		t.Fatalf("child1 = %+v", child1)
	}

	child2, created, err := store.CreateJob(ctx, NewJob{
		Source:      "trigger",
		Origin:      OriginTrigger,
		Repo:        "owner/repo",
		Title:       "Ship feature",
		Body:        "Ship feature",
		Agent:       "deploy",
		ParentJobID: parent.ID,
		MergeSHA:    "deadbeef1234",
		CreatedBy:   "trigger",
		SourceKey:   "trigger:run_1:start-deploy",
	})
	if err != nil || !created {
		t.Fatalf("create child2: created=%v err=%v", created, err)
	}
	if child2.MergeSHA != "deadbeef1234" || child2.ParentJobID != parent.ID {
		t.Fatalf("child2 = %+v", child2)
	}

	if _, _, err := store.CreateJob(ctx, NewJob{
		Source:    "run",
		Origin:    OriginAPI,
		Repo:      "owner/repo",
		Title:     "Unrelated",
		Body:      "Unrelated",
		Agent:     "default",
		CreatedBy: "bob",
		SourceKey: "run:unrelated",
	}); err != nil {
		t.Fatal(err)
	}

	children, err := store.ChildJobs(ctx, parent.ID)
	if err != nil {
		t.Fatalf("ChildJobs: %v", err)
	}
	if len(children) != 2 || children[0].ID != child1.ID || children[1].ID != child2.ID {
		t.Fatalf("children = %+v, want [%s, %s]", children, child1.ID, child2.ID)
	}
	if children[1].MergeSHA != "deadbeef1234" {
		t.Fatalf("children[1].MergeSHA = %q, want deadbeef1234", children[1].MergeSHA)
	}

	empty, err := store.ChildJobs(ctx, "")
	if err != nil || len(empty) != 0 {
		t.Fatalf("ChildJobs(\"\") = %v, %v", empty, err)
	}
}

func triggersOf(t *testing.T, store *Store, jobID string) []Trigger {
	t.Helper()
	var triggers []Trigger
	for _, row := range deliveries(t, store, jobID) {
		if row.Kind != DeliverTrigger {
			continue
		}
		var trigger Trigger
		if err := row.Decode(&trigger); err != nil {
			t.Fatal(err)
		}
		triggers = append(triggers, trigger)
	}
	return triggers
}

func TestTriggersAreWrittenWithCompleteRunSetPRStateAndSetShipping(t *testing.T) {
	ctx := t.Context()

	t.Run("CompleteRun writes triggers with the run's end", func(t *testing.T) {
		store := openStore(t)
		parent := createJob(t, store, "pt-complete")
		claim := claimRun(t, store, parent)

		wantVars := map[string]string{"environment": "staging", "region": "us-east-1"}
		_, transitioned, err := store.CompleteRun(ctx, runstore.Completion{
			RunID:  claim.Run.ID,
			Status: runs.Succeeded,
		}, jobs.RunEnded{
			Report:       &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done"},
			StepTriggers: true,
		}, []Trigger{
			{
				SourceKey:   "trigger:" + claim.Run.ID + ":step-b",
				ParentJobID: parent.ID,
				Pipeline:    "deploy",
				Repo:        parent.Repo,
				Prompt:      "Deploy B",
				Vars:        wantVars,
				SourceURL:   "https://example.test/#/jobs/" + parent.ID,
				CreatedBy:   OriginTrigger,
			},
			{
				SourceKey:   "trigger:" + claim.Run.ID + ":step-a",
				ParentJobID: parent.ID,
				Pipeline:    "notify",
				Repo:        parent.Repo,
				Prompt:      "Notify A",
				CreatedBy:   OriginTrigger,
			},
		}, nil)
		if err != nil || !transitioned {
			t.Fatalf("CompleteRun: transitioned=%v err=%v", transitioned, err)
		}

		// Insertion order is preserved (step-b before step-a).
		pending := triggersOf(t, store, parent.ID)
		if len(pending) != 2 {
			t.Fatalf("triggers = %+v", pending)
		}
		if pending[0].SourceKey != "trigger:"+claim.Run.ID+":step-b" || !maps.Equal(pending[0].Vars, wantVars) || pending[0].SourceURL != "https://example.test/#/jobs/"+parent.ID {
			t.Fatalf("pending[0] = %+v", pending[0])
		}
		if pending[1].SourceKey != "trigger:"+claim.Run.ID+":step-a" || pending[1].Pipeline != "notify" {
			t.Fatalf("pending[1] = %+v", pending[1])
		}

		if err := store.DeleteJob(ctx, parent.ID); err != nil {
			t.Fatalf("DeleteJob: %v", err)
		}
		if afterDelete := triggersOf(t, store, parent.ID); len(afterDelete) != 0 {
			t.Fatalf("triggers after DeleteJob = %+v", afterDelete)
		}
	})

	t.Run("SetPRState persists on_merge triggers only on non-cancelled jobs.PRMerged", func(t *testing.T) {
		store := openStore(t)
		now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

		tk1 := createJob(t, store, "pt-pr-merged")
		if _, _, err := store.Apply(ctx, tk1.ID, jobstest.EndedAsPR(jobs.PRReady, 10)); err != nil {
			t.Fatal(err)
		}
		listed1, err := store.Job(ctx, tk1.ID)
		if err != nil {
			t.Fatal(err)
		}
		_, same, err := store.SetPRState(ctx, listed1, PRUpdate{
			Number: 10,
			State:  jobs.PRMerged,
			At:     now,
			Triggers: []Trigger{{
				SourceKey:   "on_merge:" + tk1.ID + ":0:deploy",
				ParentJobID: tk1.ID,
				Pipeline:    "deploy",
				Repo:        tk1.Repo,
				Prompt:      "Deploy merged PR",
				MergeSHA:    "deadbeef",
				CreatedBy:   OriginTrigger,
			}},
		})
		if err != nil || !same {
			t.Fatalf("SetPRState merged: same=%v err=%v", same, err)
		}

		tk2 := createJob(t, store, "pt-pr-cancelled")
		if _, _, err := store.Apply(ctx, tk2.ID, jobstest.EndedAsPR(jobs.PRReady, 11)); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Cancel(ctx, tk2.ID, "alice"); err != nil {
			t.Fatal(err)
		}
		listed2, err := store.Job(ctx, tk2.ID)
		if err != nil {
			t.Fatal(err)
		}
		_, same, err = store.SetPRState(ctx, listed2, PRUpdate{
			Number: 11,
			State:  jobs.PRMerged,
			At:     now,
			Triggers: []Trigger{{
				SourceKey:   "on_merge:" + tk2.ID + ":0:deploy",
				ParentJobID: tk2.ID,
				Pipeline:    "deploy",
				Repo:        tk2.Repo,
				Prompt:      "Should not persist",
				CreatedBy:   OriginTrigger,
			}},
		})
		if err != nil || !same {
			t.Fatalf("SetPRState cancelled: same=%v err=%v", same, err)
		}

		tk3 := createJob(t, store, "pt-pr-closed")
		if _, _, err := store.Apply(ctx, tk3.ID, jobstest.EndedAsPR(jobs.PRReady, 12)); err != nil {
			t.Fatal(err)
		}
		listed3, err := store.Job(ctx, tk3.ID)
		if err != nil {
			t.Fatal(err)
		}
		_, same, err = store.SetPRState(ctx, listed3, PRUpdate{
			Number: 12,
			State:  jobs.PRClosed,
			At:     now,
			Triggers: []Trigger{{
				SourceKey:   "on_merge:" + tk3.ID + ":0:deploy",
				ParentJobID: tk3.ID,
				Pipeline:    "deploy",
				Repo:        tk3.Repo,
				Prompt:      "Should not persist",
				CreatedBy:   OriginTrigger,
			}},
		})
		if err != nil || !same {
			t.Fatalf("SetPRState closed: same=%v err=%v", same, err)
		}

		pending := triggersOf(t, store, tk1.ID)
		if len(pending) != 1 || pending[0].ParentJobID != tk1.ID || pending[0].MergeSHA != "deadbeef" {
			t.Fatalf("triggers = %+v", pending)
		}
		for _, id := range []string{tk2.ID, tk3.ID} {
			if got := triggersOf(t, store, id); len(got) != 0 {
				t.Fatalf("triggers of %s = %+v, want none", id, got)
			}
		}
	})

	t.Run("SetShipping persists on_merge triggers only on Merged", func(t *testing.T) {
		store := openStore(t)
		now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

		tk := createJob(t, store, "pt-shipping")
		if _, _, err := store.Apply(ctx, tk.ID, jobstest.RunEnd{
			State:    jobs.PRReady,
			PRNumber: 20,
			Shipping: `{"head":"sha1"}`,
		}.Ended()); err != nil {
			t.Fatal(err)
		}
		listed, err := store.Job(ctx, tk.ID)
		if err != nil {
			t.Fatal(err)
		}
		_, changed, err := store.SetShipping(ctx, listed, Shipped{
			Merged: true,
			At:     now,
			Triggers: []Trigger{{
				SourceKey:   "on_merge:" + tk.ID + ":0:deploy",
				ParentJobID: tk.ID,
				Pipeline:    "deploy",
				Repo:        tk.Repo,
				Prompt:      "Auto-merged",
				MergeSHA:    "cafebabe",
				CreatedBy:   OriginTrigger,
			}},
		})
		if err != nil || !changed {
			t.Fatalf("SetShipping merged: changed=%v err=%v", changed, err)
		}

		pending := triggersOf(t, store, tk.ID)
		if len(pending) != 1 || pending[0].MergeSHA != "cafebabe" {
			t.Fatalf("triggers = %+v", pending)
		}
	})
}

// A linked job keeps the jobs it starts later, and a rebuild from its log
// keeps them, so neither a restart nor a rebuild loses one.
func TestALinkedJobKeepsTheJobsItStartsLater(t *testing.T) {
	store := openStore(t)
	ctx := t.Context()
	later := Later{
		OnPR: []Trigger{{Pipeline: "change", Repo: "acme/mobile", Prompt: "Read the currency.", Home: "acme/home"}},
		OnMerge: []Trigger{{
			Pipeline: "careful", Repo: "acme/storefront", Title: "Show the currency", Prompt: "Show it.", Vars: map[string]string{"reference": "PAY-12"}, Home: "acme/home",
			Later: Later{OnMerge: []Trigger{{Pipeline: "change", Repo: "acme/home", Prompt: "Document it.", Home: "acme/home"}}},
		}},
	}
	job, created, err := store.CreateJob(ctx, NewJob{
		Source: OriginTrigger, Origin: OriginTrigger, Repo: "acme/payments-api", Title: "Add currency", Body: "Add currency.",
		Agent: "change", CreatedBy: OriginTrigger, SourceKey: "trigger:run_1:start-work:0", Later: later,
	})
	if err != nil || !created {
		t.Fatalf("create: created=%v err=%v", created, err)
	}
	if got := reload(t, store, job.ID).Later; !reflect.DeepEqual(got, later) {
		t.Fatalf("later = %+v, want %+v", got, later)
	}
	if _, err := store.q().ExecContext(ctx, `UPDATE jobs SET later_jobs='' WHERE id=?`, job.ID); err != nil {
		t.Fatal(err)
	}
	if rebuilt, err := store.RebuildProjections(ctx); err != nil || rebuilt.Changed != 1 {
		t.Fatalf("rebuilt = %+v, err = %v", rebuilt, err)
	}
	if got := reload(t, store, job.ID).Later; !reflect.DeepEqual(got, later) {
		t.Fatalf("later after a rebuild = %+v, want %+v", got, later)
	}
	if plain := createJob(t, store, "run:plain"); !plain.Later.IsZero() {
		t.Fatalf("a job no plan listed anything under has %+v", plain.Later)
	}
}
