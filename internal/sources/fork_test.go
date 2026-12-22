package sources

import (
	"errors"
	"testing"

	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

func newForkIntake(t *testing.T) *Intake {
	t.Helper()
	intake := newEvalIntake(t)
	intake.Pipelines = func(name string) (factory.Pipeline, bool) {
		return factory.Pipeline{Name: name, Inputs: map[string]factory.Input{"area": {}}}, true
	}
	return intake
}

func TestAForkTriesTheWorkOfTheFirstJobFromTheSameCommit(t *testing.T) {
	intake := newForkIntake(t)
	first := finishedJob(t, intake, "api:first", evalBase)
	fork, created, err := intake.Fork(t.Context(), ForkRequest{Key: "one", Job: first, ActsFor: jobs.ActsForOperator}, "bob")
	if err != nil || !created {
		t.Fatalf("created = %t, err = %v", created, err)
	}
	if fork.ForkOf != first.ID || fork.BaseSHA != evalBase || fork.ParentJobID != "" || fork.Eval || fork.Repo != first.Repo || fork.BaseBranch != "develop" ||
		fork.Agent != first.Agent || fork.Title != first.Title || fork.Override != first.Override || fork.Vars["area"] != "parser" || fork.MergeSHA != mergeSHA || fork.CreatedBy != "bob" {
		t.Fatalf("fork = %+v", fork)
	}
	if fork.Branch() == first.Branch() {
		t.Fatalf("the fork shares the branch %s", fork.Branch())
	}
	if got := intake.Store.Request(t.Context(), fork); got != "Fix the bug in parse.go" {
		t.Fatalf("the fork's request = %q", got)
	}
	if again, created, err := intake.Fork(t.Context(), ForkRequest{Key: "one", Job: first, ActsFor: jobs.ActsForOperator}, "bob"); err != nil || created || again.ID != fork.ID {
		t.Fatalf("the same key gave %s, created = %t, err = %v; want %s", again.ID, created, err, fork.ID)
	}
}

func TestAForkChangesWhatItNames(t *testing.T) {
	intake := newForkIntake(t)
	first := finishedJob(t, intake, "api:first", evalBase)
	for name, test := range map[string]struct {
		request     ForkRequest
		want        harness.Override
		wantRequest string
	}{
		"the prompt":  {ForkRequest{Prompt: "  Rewrite parse.go\n"}, first.Override, "Rewrite parse.go"},
		"the model":   {ForkRequest{Override: harness.Override{Model: "gpt-5-mini"}}, harness.Override{Harness: "codex", Model: "gpt-5-mini"}, "Fix the bug in parse.go"},
		"the harness": {ForkRequest{Override: harness.Override{Harness: "claude"}}, harness.Override{Harness: "claude"}, "Fix the bug in parse.go"},
	} {
		test.request.Key, test.request.Job, test.request.ActsFor = name, first, jobs.ActsForOperator
		fork, _, err := intake.Fork(t.Context(), test.request, "bob")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := intake.Store.Request(t.Context(), fork); fork.Override != test.want || got != test.wantRequest {
			t.Errorf("%s: override = %+v, request = %q; want %+v and %q", name, fork.Override, got, test.want, test.wantRequest)
		}
	}
}

func TestAForkOfAForkStartsFromTheSameCommit(t *testing.T) {
	intake := newForkIntake(t)
	first := finishedJob(t, intake, "api:first", evalBase)
	fork, _, err := intake.Fork(t.Context(), ForkRequest{Key: "one", Job: first, ActsFor: jobs.ActsForOperator}, "bob")
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := intake.Fork(t.Context(), ForkRequest{Key: "one", Job: fork, ActsFor: jobs.ActsForOperator}, "bob")
	if err != nil || second.ForkOf != fork.ID || second.BaseSHA != evalBase {
		t.Fatalf("fork of a fork = %+v, err = %v", second, err)
	}
}

func TestAForkNeedsAKeyAStartCommitAndAJobThatIsNoEval(t *testing.T) {
	intake := newForkIntake(t)
	first := finishedJob(t, intake, "api:first", evalBase)
	noCheckout := finishedJob(t, intake, "api:no-checkout", "")
	evalJob := first
	evalJob.Eval, evalJob.BaseSHA = true, evalBase
	for name, test := range map[string]struct {
		request ForkRequest
		want    error
	}{
		"no key":             {ForkRequest{Job: first}, ErrInvalidRequest},
		"no start commit":    {ForkRequest{Key: "one", Job: noCheckout}, ErrCannotFork},
		"an eval job":        {ForkRequest{Key: "one", Job: evalJob}, ErrCannotFork},
		"an unknown harness": {ForkRequest{Key: "one", Job: first, Override: harness.Override{Harness: "abacus"}}, ErrInvalidRequest},
	} {
		if _, _, err := intake.Fork(t.Context(), test.request, "bob"); !errors.Is(err, test.want) {
			t.Errorf("%s: err = %v, want %v", name, err, test.want)
		}
	}
}
