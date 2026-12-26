package engine_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/orchestrator"
)

var gateAnswers = map[string]func(engine.PersonActions, context.Context, string, engine.GateAnswer) (record.Job, error){
	"approval": func(p engine.PersonActions, ctx context.Context, job string, answer engine.GateAnswer) (record.Job, error) {
		return p.Approve(ctx, job, "bob", "", answer)
	},
	"denial": func(p engine.PersonActions, ctx context.Context, job string, answer engine.GateAnswer) (record.Job, error) {
		return p.Deny(ctx, job, "bob", "", answer)
	},
}

func personActions(e *engine.Engine) engine.PersonActions {
	return engine.PersonActions{Access: anyJobWritable{storeOf(e)}, Signals: e}
}

func refusedAsReadBefore(t *testing.T, err error) {
	t.Helper()
	var refused *engine.RefusedError
	if !errors.As(err, &refused) || refused.Because != engine.StateForbids || !strings.Contains(err.Error(), "since you read") {
		t.Errorf("err = %v, want it refused because the job ran again since the person read its gate", err)
	}
}

func TestAnAnswerCountsOnlyForTheGateThatThePersonRead(t *testing.T) {
	for name, answer := range gateAnswers {
		t.Run(name, func(t *testing.T) {
			e, job := twoGates(t)
			first := pauseAt(t, e, "approve-spec")
			if _, err := personActions(e).Approve(t.Context(), job.ID, "alice", "", engine.GateAnswer{Run: first.RunID}); err != nil {
				t.Fatal(err)
			}
			second := pauseAt(t, e, "approve-prod")

			_, err := answer(personActions(e), t.Context(), job.ID, engine.GateAnswer{Run: first.RunID})
			refusedAsReadBefore(t, err)
			if got := reloaded(t, e, job); got.State != jobs.Waiting || got.Gate.Step != "approve-prod" {
				t.Fatalf("job = %s with gate %+v, want it still at approve-prod", got.State, got.Gate)
			}
			if got, err := answer(personActions(e), t.Context(), job.ID, engine.GateAnswer{Run: second.RunID}); err != nil || got.State == jobs.Waiting {
				t.Fatalf("the answer of someone who read the gate = %s, %v, want it to count", got.State, err)
			}
		})
	}
}

func TestAnApprovalNamesTheGateAgainWhenTheJobReachesTheNextOneMeanwhile(t *testing.T) {
	e, job := twoGates(t)
	first := pauseAt(t, e, "approve-spec")
	fakeForge(e).BlobsFunc = func(context.Context, forge.RepoRef, string, []string) (string, map[string]string, error) {
		fakeForge(e).BlobsFunc = nil
		if _, err := e.Signal(t.Context(), job.ID, orchestrator.ApproveGate{By: "alice"}); err != nil {
			t.Error(err)
		}
		pauseAt(t, e, "approve-prod")
		return "", nil, nil
	}
	_, err := personActions(e).Approve(t.Context(), job.ID, "bob", "", engine.GateAnswer{Run: first.RunID})
	refusedAsReadBefore(t, err)
	if got := reloaded(t, e, job); got.State != jobs.Waiting || got.Gate.Step != "approve-prod" {
		t.Fatalf("job = %s with gate %+v, want it still at approve-prod", got.State, got.Gate)
	}
}

func TestASecondAnswerToOneGateSaysThatTheJobDoesNotWait(t *testing.T) {
	for name, answer := range gateAnswers {
		t.Run(name, func(t *testing.T) {
			e, job := twoGates(t)
			read := engine.GateAnswer{Run: pauseAt(t, e, "approve-spec").RunID}
			if _, err := personActions(e).Approve(t.Context(), job.ID, "alice", "", read); err != nil {
				t.Fatal(err)
			}
			if _, err := answer(personActions(e), t.Context(), job.ID, read); !errors.Is(err, jobs.ErrNotWaiting) {
				t.Fatalf("err = %v, want %v", err, jobs.ErrNotWaiting)
			}
		})
	}
}
