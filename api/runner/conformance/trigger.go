package conformance

import (
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// The cases of trigger steps, which run only for a runner that runs them.

func (c *check) startTriggers() {
	c.Helper()
	if !c.triggers {
		c.Skip("conformance.Options.TriggerSteps says the runner runs no trigger steps")
	}
	c.start()
}

var startWork = runnerv1.Step{Name: "start-work", Trigger: &runnerv1.Trigger{From: "jobs.json", Pipelines: []string{"default"}, Max: 2}}

// "A trigger step with `from` reads that file in `$JIDOKA_DIR` and reports its
// entries in `jobs`", and "An empty list passes and reports no jobs."
func triggerFromAFile(c *check) {
	c.startTriggers()
	plan := step("plan", `printf '%s' '[{"repo":"acme/storefront","title":"Show the currency","prompt":"Show it.","pipeline":"default","vars":{"area":"web"}}]' > "$JIDOKA_DIR/jobs.json"`)
	steps := []runnerv1.Step{plan, startWork, step("after", "true")}
	run := newRun(steps...)
	done := c.complete(run)
	if done.State != "succeeded" {
		c.Fatalf("completion state %q (failed step %q: %s), want succeeded", done.State, done.FailedStep, done.Error)
	}
	c.stages(done, steps, "succeeded", "succeeded", "succeeded")
	want := runnerv1.LinkedJob{Repo: "acme/storefront", Title: "Show the currency", Prompt: "Show it.", Pipeline: "default", Vars: map[string]string{"area": "web"}}
	if len(done.Triggers) != 1 || done.Triggers[0].Step != "start-work" || done.Triggers[0].Pipeline != "" || len(done.Triggers[0].Jobs) != 1 || !sameJob(done.Triggers[0].Jobs[0], want) {
		c.Errorf("triggers %+v, want start-work with %+v", done.Triggers, want)
	}

	empty := newRun(step("plan", `echo '[]' > "$JIDOKA_DIR/jobs.json"`), startWork)
	done = c.complete(empty)
	if done.State != "succeeded" || len(done.Triggers) != 1 || len(done.Triggers[0].Jobs) != 0 {
		c.Errorf("an empty list completed in state %q with triggers %+v, want succeeded and start-work with no jobs", done.State, done.Triggers)
	}
}

// "A file that is missing, is not such a list or has more than `max` entries
// fails the step."
func triggerFromABadFile(c *check) {
	c.startTriggers()
	for _, plan := range []string{
		"true",
		`echo 'acme/storefront' > "$JIDOKA_DIR/jobs.json"`,
		`echo '[{"repo":"a/a","prompt":"x"},{"repo":"a/b","prompt":"x"},{"repo":"a/c","prompt":"x"}]' > "$JIDOKA_DIR/jobs.json"`,
	} {
		steps := []runnerv1.Step{step("plan", plan), startWork, step("after", "true")}
		done := c.complete(newRun(steps...))
		if done.State != "failed" || done.FailedStep != "start-work" || len(done.Triggers) != 0 {
			c.Errorf("after %q: completion state %q, failed step %q, triggers %+v, want failed at start-work with none", plan, done.State, done.FailedStep, done.Triggers)
		}
		c.stages(done, steps, "succeeded", "failed", runnerv1.StageSkipped)
	}
}

func sameJob(got, want runnerv1.LinkedJob) bool {
	return got.Repo == want.Repo && got.Title == want.Title && got.Prompt == want.Prompt && got.Pipeline == want.Pipeline && len(got.Vars) == len(want.Vars) && got.Vars["area"] == want.Vars["area"]
}
