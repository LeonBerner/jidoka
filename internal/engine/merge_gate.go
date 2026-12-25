package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

// runPart is the part of pipeline that run carries out. For a merge gate run,
// it is checkout and the steps of the merge gate run. For any other run, it is
// the steps before it. It is false for a merge gate run whose pipeline has
// none.
func runPart(pipeline factory.Pipeline, run runstore.Run) (factory.Pipeline, bool) {
	if run.Head == "" {
		return pipeline.BeforeMergeGate(), true
	}
	return pipeline.MergeGate()
}

func (e *Engine) mergeGateHead(ctx context.Context, fac *factory.Factory, job jobstore.Job, number int) (string, error) {
	if fac == nil {
		return "", nil
	}
	if pipeline, ok := fac.Pipeline(job.Agent); !ok || pipeline.MergeGateRun == "" {
		return "", nil
	}
	host, repo, err := e.forges().Resolve(job.Repo)
	if err != nil {
		return "", err
	}
	pull, err := host.PullRequest(ctx, repo, number)
	if err != nil {
		return "", fmt.Errorf("read the head of pull request #%d: %w", number, err)
	}
	if pull.HeadSHA == "" {
		fmt.Fprintf(e.Log, "jidoka: job %s: the forge names no head of pull request #%d to judge, so it waits for a person\n", job.ID, number)
	}
	return pull.HeadSHA, nil
}

// handedOverShip takes the merge rules from the pipeline's own `jidoka merge`
// step, because a container runner reports its own result. It names head, not
// the head the run reported. So a commit pushed while the run ran gets neither
// a merge nor a PR Steward run.
func handedOverShip(fac *factory.Factory, pipelineName string, reported *runnerv1.Ship, head string) *runnerv1.Ship {
	if reported == nil || fac == nil {
		return nil
	}
	pipeline, ok := fac.Pipeline(pipelineName)
	if !ok {
		return nil
	}
	policy, ok := pipeline.MergePolicy()
	if !ok {
		return nil
	}
	handed := *reported
	handed.WithoutReview = policy.WithoutReview
	switch {
	case handed.Hold != "":
	case handed.Head == "":
		handed.Hold = ship.ErrNoHead.Error()
	case handed.Head != head:
		handed.Hold = ship.ErrHeadMoved.Error()
	case policy.Observe:
		handed.Hold = "auto-merge is off"
	case policy.RequireGate && handed.MergeGateDecision == "":
		handed.Hold = contract.ErrNoGate.Error()
	}
	handed.Head = head
	return &handed
}

func mergeGateOf(request runnerv1.Ship) *jobs.MergeGate {
	decision := strings.TrimSpace(request.MergeGateDecision)
	risk := strings.TrimSpace(request.MergeGateRisk)
	reason := strings.TrimSpace(request.MergeGateReason)
	if decision == "" && risk == "" && reason == "" {
		return nil
	}
	return &jobs.MergeGate{
		Decision: decision,
		Risk:     risk,
		Reason:   reason,
	}
}

// replayPR gives 0 to any run but the eval job's merge gate run. So the agent
// an eval tries never learns where the change it is meant to make is.
func (e *Engine) replayPR(ctx context.Context, job jobstore.Job, run runstore.Run) (int, error) {
	if !job.Eval || run.Head == "" {
		return 0, nil
	}
	original, err := e.Store.Job(ctx, job.ReplayOf)
	if errors.Is(err, jobstore.ErrNotFound) {
		return 0, nil
	}
	if err != nil || original.PRState != jobs.PRMerged {
		return 0, err
	}
	return original.PRNumber, nil
}
