package sources

import (
	"context"
	"errors"
	"testing"

	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

type writable func(ctx context.Context, id string) (jobstore.Job, error)

func (w writable) Writable(ctx context.Context, id string, _ jobs.ActsFor, _ string) (jobstore.Job, error) {
	return w(ctx, id)
}

func newForkIntake(t *testing.T) *Intake {
	t.Helper()
	intake := newEvalIntake(t)
	intake.load(map[string]factory.Pipeline{"default": {Name: "default", Inputs: map[string]factory.Input{"area": {}}}})
	intake.Access = writable(intake.Store.Job)
	return intake
}

func TestAForkTriesTheWorkOfTheFirstJobFromTheSameCommit(t *testing.T) {
	intake := newForkIntake(t)
	first := finishedJob(t, intake, "api:first", evalBase)
	fork, created, err := intake.Fork(t.Context(), ForkRequest{Key: "one", JobID: first.ID, ActsFor: jobs.ActsForOperator}, "bob")
	if err != nil || !created {
		t.Fatalf("created = %t, err = %v", created, err)
	}
	if fork.ForkOf != first.ID || fork.BaseSHA != evalBase || fork.ParentJobID != "" || fork.Eval || fork.Repo != first.Repo || fork.BaseBranch != "develop" ||
		fork.Agent != first.Agent || fork.Title != first.Title || fork.AgentOptions != first.AgentOptions || fork.Vars["area"] != "parser" || fork.MergeSHA != mergeSHA || fork.CreatedBy != "bob" {
		t.Fatalf("fork = %+v", fork)
	}
	if fork.Branch() == first.Branch() {
		t.Fatalf("the fork shares the branch %s", fork.Branch())
	}
	if got := intake.Store.Request(t.Context(), fork); got != "Fix the bug in parse.go" {
		t.Fatalf("the fork's request = %q", got)
	}
	if again, created, err := intake.Fork(t.Context(), ForkRequest{Key: "one", JobID: first.ID, ActsFor: jobs.ActsForOperator}, "bob"); err != nil || created || again.ID != fork.ID {
		t.Fatalf("the same key gave %s, created = %t, err = %v; want %s", again.ID, created, err, fork.ID)
	}
}

func TestAForkChangesWhatItNames(t *testing.T) {
	intake := newForkIntake(t)
	first := finishedJob(t, intake, "api:first", evalBase)
	for name, test := range map[string]struct {
		request     ForkRequest
		want        contract.AgentOptions
		wantRequest string
	}{
		"the prompt":  {ForkRequest{Prompt: "  Rewrite parse.go\n"}, first.AgentOptions, "Rewrite parse.go"},
		"the model":   {ForkRequest{AgentOptions: contract.AgentOptions{Model: "gpt-5-mini"}}, contract.AgentOptions{Harness: "codex", Model: "gpt-5-mini"}, "Fix the bug in parse.go"},
		"the harness": {ForkRequest{AgentOptions: contract.AgentOptions{Harness: "claude"}}, contract.AgentOptions{Harness: "claude"}, "Fix the bug in parse.go"},
	} {
		test.request.Key, test.request.JobID, test.request.ActsFor = name, first.ID, jobs.ActsForOperator
		fork, _, err := intake.Fork(t.Context(), test.request, "bob")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := intake.Store.Request(t.Context(), fork); fork.AgentOptions != test.want || got != test.wantRequest {
			t.Errorf("%s: override = %+v, request = %q; want %+v and %q", name, fork.AgentOptions, got, test.want, test.wantRequest)
		}
	}
}

func TestAForkOfAForkStartsFromTheSameCommit(t *testing.T) {
	intake := newForkIntake(t)
	first := finishedJob(t, intake, "api:first", evalBase)
	fork, _, err := intake.Fork(t.Context(), ForkRequest{Key: "one", JobID: first.ID, ActsFor: jobs.ActsForOperator}, "bob")
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := intake.Fork(t.Context(), ForkRequest{Key: "one", JobID: fork.ID, ActsFor: jobs.ActsForOperator}, "bob")
	if err != nil || second.ForkOf != fork.ID || second.BaseSHA != evalBase {
		t.Fatalf("fork of a fork = %+v, err = %v", second, err)
	}
}

func TestAForkNeedsAKeyAStartCommitAndAJobThatIsNoEval(t *testing.T) {
	intake := newForkIntake(t)
	first := finishedJob(t, intake, "api:first", evalBase)
	noCheckout := finishedJob(t, intake, "api:no-checkout", "")
	evalJob := first
	evalJob.ID, evalJob.Eval, evalJob.BaseSHA = "eval", true, evalBase
	intake.Access = writable(func(ctx context.Context, id string) (jobstore.Job, error) {
		if id == evalJob.ID {
			return evalJob, nil
		}
		return intake.Store.Job(ctx, id)
	})
	for name, test := range map[string]struct {
		request ForkRequest
		want    error
	}{
		"no key":             {ForkRequest{JobID: first.ID}, ErrInvalidRequest},
		"no start commit":    {ForkRequest{Key: "one", JobID: noCheckout.ID}, ErrCannotFork},
		"an eval job":        {ForkRequest{Key: "one", JobID: evalJob.ID}, ErrCannotFork},
		"an unknown harness": {ForkRequest{Key: "one", JobID: first.ID, AgentOptions: contract.AgentOptions{Harness: "abacus"}}, ErrInvalidRequest},
	} {
		if _, _, err := intake.Fork(t.Context(), test.request, "bob"); !errors.Is(err, test.want) {
			t.Errorf("%s: err = %v, want %v", name, err, test.want)
		}
	}
}

func TestAForkOfAJobThatTheAskerCannotWriteToStartsNothing(t *testing.T) {
	intake := newForkIntake(t)
	first := finishedJob(t, intake, "api:first", evalBase)
	refusal := errors.New("no")
	intake.Access = writable(func(context.Context, string) (jobstore.Job, error) { return jobstore.Job{}, refusal })
	fork, created, err := intake.Fork(t.Context(), ForkRequest{JobID: first.ID}, "bob")
	if !errors.Is(err, refusal) || created || fork.ID != "" {
		t.Fatalf("fork = %q, created = %t, err = %v; want the refusal before any other error", fork.ID, created, err)
	}
}
