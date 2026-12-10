package engine

import (
	"context"
	"fmt"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// runPart is the part of pipeline that run carries out: for a merge gate run,
// checkout and the steps of the merge gate run, and for any other run, the
// steps before it. It is false for a merge gate run whose pipeline has none.
func runPart(pipeline factory.Pipeline, run runstore.Run) (factory.Pipeline, bool) {
	if run.Head == "" {
		return pipeline.BeforeMergeGate(), true
	}
	return pipeline.MergeGate()
}

// mergeGateHead is the head of the open pull request number that a job's run
// left, when the job's pipeline has a merge gate run to judge it. It is empty
// when the pipeline has none, and when the forge names no head the merge gate
// run can check out: the pull request then waits for a person.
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

// handedOverShip is the pull request a merge gate run handed over, with the
// merge rules of the pipeline's own `jidoka merge` step in place of the ones the
// run reported, held unless it names head, the commit the run was given to
// judge. It names head whatever head the run reported, so a commit a person
// pushed while the run ran gets neither a merge nor a PR Steward run. It is nil
// when the run handed nothing over or the pipeline has no merge step: a
// container runner reports its own result, so only the factory says whether
// and how a pipeline merges.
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
		handed.Hold = ship.ErrNoGate.Error()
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
