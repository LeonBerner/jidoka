package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

// mergeOrder is what a linked job that another one started on_pr waits for
// before it merges. A job that no on_pr entry started waits for nothing.
type mergeOrder struct {
	parent jobstore.Job
	// waits says the parent did not merge yet and still can.
	waits bool
	// cannot says why the parent can no longer merge, or is empty.
	cannot string
}

// The order comes from the tree: the request key that laterTriggers gave the
// job, and the parent it recorded. No file or agent names the job to wait for.
func (e *Engine) mergeOrder(ctx context.Context, job jobstore.Job) (mergeOrder, error) {
	if job.ParentJobID == "" || job.Eval {
		return mergeOrder{}, nil
	}
	key, err := e.Store.RequestKey(ctx, job.ID)
	if err != nil {
		return mergeOrder{}, err
	}
	if !strings.HasPrefix(key, "on_pr:") {
		return mergeOrder{}, nil
	}
	parent, err := e.Store.Job(ctx, job.ParentJobID)
	if errors.Is(err, jobstore.ErrNotFound) {
		return mergeOrder{parent: jobstore.Job{ID: job.ParentJobID}, cannot: "is gone"}, nil
	}
	if err != nil {
		return mergeOrder{}, err
	}
	order := mergeOrder{parent: parent}
	switch {
	case parent.PRState == jobs.PRMerged || parent.MergedAt != nil:
	case parent.PRState == jobs.PRClosed:
		order.cannot = fmt.Sprintf("closed pull request #%d without merging it", parent.PRNumber)
	case parent.State == jobs.Cancelled:
		order.cannot = "was cancelled"
	case parent.State == jobs.Failed:
		order.cannot = "failed"
	case parent.State == jobs.Done:
		order.cannot = "ended with no merged pull request"
	default:
		order.waits = true
	}
	return order, nil
}

func (e *Engine) parentName(parent jobstore.Job) string {
	name := "job " + parent.ID
	if parent.Repo != "" {
		name += " in " + parent.Repo
	}
	return name
}

// wakeAwaiting wakes the linked jobs whose merge waits for parentID, so they
// look again at once and not at their next look.
func (e *Engine) wakeAwaiting(ctx context.Context, parentID string) {
	children, err := e.Store.ChildJobs(ctx, parentID)
	if err != nil {
		fmt.Fprintf(e.Log, "jidoka: job %s: find the jobs whose merge waits for it: %v\n", parentID, err)
		return
	}
	for _, child := range children {
		if child.AwaitsMerge == parentID {
			e.changed(child.ID)
		}
	}
}
