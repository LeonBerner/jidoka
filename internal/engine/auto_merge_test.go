package engine

import (
	"context"
	"errors"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// autoMerging gives every project the same setting.
func autoMerging(on bool) func(context.Context, string) (bool, error) {
	return func(context.Context, string) (bool, error) { return on, nil }
}

func TestARunIsToldWhetherItsOwnProjectAutoMergesWhenItGoesOut(t *testing.T) {
	e := newEngine(t)
	merging := map[string]bool{}
	e.AutoMerges = func(_ context.Context, repo string) (bool, error) { return merging[repo], nil }
	told := map[string]string{}
	for _, repo := range []string{"owner/repo", "owner/other"} {
		newJob(t, e, jobstore.NewJob{Repo: repo, Source: "api:" + repo})
	}
	queueRuns(t, e)
	// The setting changes after the runs were queued.
	merging["owner/other"] = true
	for range 2 {
		run := assignRun(t, e)
		told[run.Repository] = run.Vars["auto_merge"]
	}
	if told["owner/repo"] != "false" || told["owner/other"] != "true" {
		t.Fatalf("auto_merge = %v, want only owner/other told true", told)
	}
}

func TestNothingMergesWhileAProjectsAutoMergeCannotBeRead(t *testing.T) {
	e, pull, job := handedOver(t, true, &runnerv1.Ship{Verdict: ship.Accepted})
	e.AutoMerges = func(context.Context, string) (bool, error) { return true, errors.New("database is gone") }
	pull.Checks = []forge.Check{{Name: "test", State: forge.CheckPass}}
	if err := e.checkPR(t.Context(), jobOf(t, e, job.ID)); err == nil || len(pull.Merged) != 0 {
		t.Fatalf("err = %v, merged %v, want an error and no merge", err, pull.Merged)
	}
	if got := jobOf(t, e, job.ID); got.State != jobs.PRReady || got.Shipping == "" {
		t.Fatalf("job = %+v, want it still waiting for its checks", got)
	}
	e.AutoMerges = autoMerging(true)
	checkPRs(t, e)
	if len(pull.Merged) != 1 {
		t.Fatalf("merged %v, want one merge once the setting can be read", pull.Merged)
	}
}
