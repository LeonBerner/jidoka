package factory

import (
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

const linkedChange = `description: Change one project.
steps:
  - name: change
    run: "true"
`

func TestATriggerReadsItsJobsFromAFile(t *testing.T) {
	fac, err := FromSources(map[string]string{
		"pipelines/change.yaml":  linkedChange,
		"pipelines/careful.yaml": "description: Change one project slowly.\ninputs:\n  reference:\n    description: The reference\nsteps:\n  - name: change\n    run: \"true\"\n",
		"pipelines/plan.yaml": `description: Plan a change across projects.
steps:
  - name: plan
    run: "true"
  - name: start-work
    trigger:
      from: jobs.json
      pipelines: [change, careful]
      max: 4
  - name: start-more
    trigger:
      from: more.json
      pipelines: [change]
`,
		"pipelines/replan.yaml": `description: Plan with a review first.
extends: plan
steps:
  - name: start-more
    trigger: change
`,
	})
	if err != nil {
		t.Fatal(err)
	}
	plan, _ := fac.Pipeline("plan")
	want := []*runnerv1.Trigger{
		{From: "jobs.json", Pipelines: []string{"change", "careful"}, Max: 4},
		{From: "more.json", Pipelines: []string{"change"}, Max: DefaultLinkedJobsMax},
	}
	for index, step := range plan.Steps[1:] {
		got := step.Trigger
		if got == nil || got.From != want[index].From || got.Pipeline != "" || got.Vars != nil || !slices.Equal(got.Pipelines, want[index].Pipelines) || got.Max != want[index].Max {
			t.Errorf("step %s trigger = %+v, want %+v", step.Name, got, want[index])
		}
	}
	// A careful job needs a reference, which only an entry can give, so loading
	// does not ask the plan for one.
	if _, err := plan.ResolveVars(nil); err != nil {
		t.Fatalf("plan asks for inputs: %v", err)
	}
	replan, _ := fac.Pipeline("replan")
	if got := replan.Steps[2].Trigger; got.Pipeline != "change" || got.From != "" || got.Pipelines != nil {
		t.Fatalf("a trigger that replaces one with from = %+v", got)
	}
}

func TestATriggerWithFromKeepsToItsRules(t *testing.T) {
	plan := func(trigger string) map[string]string {
		return map[string]string{
			"pipelines/change.yaml": linkedChange,
			"pipelines/plan.yaml":   "description: Plan.\nsteps:\n  - name: start-work\n    trigger:\n" + trigger,
		}
	}
	for name, test := range map[string]struct{ trigger, want string }{
		"from and pipeline":      {"      from: jobs.json\n      pipeline: change\n      pipelines: [change]\n", "from or pipeline, not both"},
		"from and vars":          {"      from: jobs.json\n      pipelines: [change]\n      vars:\n        a: b\n", "takes no vars"},
		"no pipelines":           {"      from: jobs.json\n", "needs pipelines"},
		"empty pipelines":        {"      from: jobs.json\n      pipelines: []\n", "needs pipelines"},
		"pipelines without from": {"      pipeline: change\n      pipelines: [change]\n", "need trigger from"},
		"max without from":       {"      pipeline: change\n      max: 3\n", "need trigger from"},
		"a path":                 {"      from: ../jobs.json\n      pipelines: [change]\n", "must be a file name"},
		"a hidden file":          {"      from: .jobs.json\n      pipelines: [change]\n", "must be a file name"},
		"max of zero":            {"      from: jobs.json\n      pipelines: [change]\n      max: 0\n", "at least 1"},
		"max that is text":       {"      from: jobs.json\n      pipelines: [change]\n      max: many\n", "whole number"},
		"a pipeline twice":       {"      from: jobs.json\n      pipelines: [change, change]\n", "twice"},
		"an unknown pipeline":    {"      from: jobs.json\n      pipelines: [change, deploy]\n", `unknown pipeline "deploy"`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := FromSources(plan(test.trigger))
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("err = %v, want one that says %q", err, test.want)
			}
		})
	}
	// on_merge starts one pipeline it names, never a file's jobs.
	_, err := FromSources(map[string]string{
		"pipelines/change.yaml": linkedChange,
		"pipelines/plan.yaml":   "description: Plan.\non_merge:\n  from: jobs.json\nsteps:\n  - name: plan\n    run: \"true\"\n",
	})
	if err == nil || !strings.Contains(err.Error(), "on_merge.from") {
		t.Fatalf("on_merge with from: %v", err)
	}
}

// Every pipeline an entry may ask for is an edge. So a plan that may start
// itself again, directly or through another pipeline, does not load.
func TestEveryPipelineATriggerMayStartCountsForTheCycleCheck(t *testing.T) {
	_, err := FromSources(map[string]string{
		"pipelines/change.yaml": "description: Change.\nsteps:\n  - name: again\n    trigger: plan\n",
		"pipelines/plan.yaml":   "description: Plan.\nsteps:\n  - name: start-work\n    trigger:\n      from: jobs.json\n      pipelines: [change]\n",
	})
	if err == nil || !strings.Contains(err.Error(), "trigger cycle") || !strings.Contains(err.Error(), "plan") {
		t.Fatalf("err = %v, want a trigger cycle", err)
	}
	_, err = FromSources(map[string]string{
		"pipelines/plan.yaml": "description: Plan.\nsteps:\n  - name: start-work\n    trigger:\n      from: jobs.json\n      pipelines: [plan]\n",
	})
	if err == nil || !strings.Contains(err.Error(), "trigger cycle: plan -> plan") {
		t.Fatalf("err = %v, want plan -> plan", err)
	}
}
