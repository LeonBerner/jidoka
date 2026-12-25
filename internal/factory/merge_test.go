package factory

import (
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/harness"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func TestMergePolicyComesFromThePipelinesMergeStep(t *testing.T) {
	cases := []struct {
		name string
		run  string
		want contract.MergePolicy
		ok   bool
	}{
		{"default pipeline", "jidoka merge --without-review --require-gate", contract.MergePolicy{WithoutReview: true, RequireGate: true}, true},
		{"review pipeline", "jidoka merge --require-gate", contract.MergePolicy{RequireGate: true}, true},
		{"bare", "jidoka merge", contract.MergePolicy{}, true},
		{"explicit values", "jidoka merge --without-review=true --require-gate=false", contract.MergePolicy{WithoutReview: true}, true},
		{"observe mode", "JIDOKA_AUTO_MERGE=false jidoka merge --without-review --require-gate", contract.MergePolicy{WithoutReview: true, RequireGate: true, Observe: true}, true},
		{"other assignment", "FOO=bar jidoka merge", contract.MergePolicy{}, true},
		{"chained command", "jidoka merge && true", contract.MergePolicy{}, false},
		{"script", "merge.sh", contract.MergePolicy{}, false},
		{"other subcommand", "jidoka push", contract.MergePolicy{}, false},
		{"unknown flag", "jidoka merge --force", contract.MergePolicy{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pipeline := Pipeline{Steps: []runnerv1.Step{{Name: "work", Run: "claude -p"}, {Name: "merge", Run: tc.run}}}
			got, ok := pipeline.MergePolicy()
			if ok != tc.ok || got != tc.want {
				t.Fatalf("MergePolicy() = %+v, %v; want %+v, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestAPipelineWithoutAMergeStepHasNoMergePolicy(t *testing.T) {
	pipeline := Pipeline{Steps: []runnerv1.Step{{Name: "implement", Run: "claude -p"}, {Name: "publish", Run: "publish.sh"}}}
	if policy, ok := pipeline.MergePolicy(); ok {
		t.Fatalf("MergePolicy() = %+v, true; want none", policy)
	}
}

func mergeGateFactory(body string, extra map[string]string) map[string]string {
	files := map[string]string{
		"agents/implement.md":  "---\nharness: claude\n---\nImplement.\n",
		"agents/merge-gate.md": "---\nharness: claude\n---\nJudge.\n",
		"pipelines/base.yaml":  body,
	}
	for name, pipeline := range extra {
		files["pipelines/"+name+".yaml"] = pipeline
	}
	return files
}

const mergingPipeline = `description: Implement, publish and merge.
merge_gate_run: merge-gate
steps:
  - name: checkout
    run: checkout.sh
  - name: implement
    agent: implement
  - name: publish
    run: publish.sh
  - name: merge-gate
    agent: merge-gate
  - name: merge
    run: jidoka merge --without-review --require-gate
`

func stepNames(pipeline Pipeline) string {
	names := make([]string, len(pipeline.Steps))
	for i, step := range pipeline.Steps {
		names[i] = step.Name
	}
	return strings.Join(names, " ")
}

func TestAMergeGateRunCarriesOutCheckoutAndTheStepsFromItsStart(t *testing.T) {
	loaded, err := FromSources(mergeGateFactory(mergingPipeline, nil))
	if err != nil {
		t.Fatal(err)
	}
	pipeline, _ := loaded.Pipeline("base")
	if got := stepNames(pipeline.BeforeMergeGate()); got != "checkout implement publish" {
		t.Fatalf("before the merge gate run: %s", got)
	}
	gate, ok := pipeline.MergeGate()
	if got := stepNames(gate); !ok || got != "checkout merge-gate merge" {
		t.Fatalf("merge gate run: %s, %v", got, ok)
	}
	if got := stepNames(pipeline); got != "checkout implement publish merge-gate merge" {
		t.Fatalf("the pipeline changed to %s", got)
	}
}

func TestAPipelineWithoutAMergeGateRunRunsEveryStepInEachRun(t *testing.T) {
	pipeline := Pipeline{Steps: []runnerv1.Step{{Name: "checkout", Run: "checkout.sh"}, {Name: "deploy", Run: "deploy.sh"}}}
	if got := stepNames(pipeline.BeforeMergeGate()); got != "checkout deploy" {
		t.Fatalf("before the merge gate run: %s", got)
	}
	if gate, ok := pipeline.MergeGate(); ok {
		t.Fatalf("MergeGate() = %+v, true; want none", gate)
	}
}

func TestAJobsOverridesStopAtTheMergeGateRun(t *testing.T) {
	loaded, err := FromSources(mergeGateFactory(mergingPipeline, nil))
	if err != nil {
		t.Fatal(err)
	}
	pipeline, _ := loaded.Pipeline("base")
	overridden := pipeline.WithOverride(harness.Override{Harness: "codex", Model: "gpt-5-codex"})
	for _, step := range overridden.BeforeMergeGate().Steps {
		if step.Harness != "codex" || step.Model != "gpt-5-codex" {
			t.Fatalf("step %s runs %q %q, want the job's codex gpt-5-codex", step.Name, step.Harness, step.Model)
		}
	}
	gate, _ := overridden.MergeGate()
	for _, step := range gate.Steps[1:] {
		if step.Harness != "" || step.Model != "" {
			t.Fatalf("merge gate run step %s runs %q %q, want what the factory says", step.Name, step.Harness, step.Model)
		}
	}
	if needs := loaded.Needs(gate); !slices.Equal(needs, []string{"claude"}) {
		t.Fatalf("the merge gate run needs %v, want [claude]", needs)
	}
}

func TestAnExtendingPipelineInheritsOrMovesTheMergeGateRun(t *testing.T) {
	loaded, err := FromSources(mergeGateFactory(mergingPipeline, map[string]string{
		"inherits": "description: Inherits.\nextends: base\n",
		"moves": `description: Reviews in the merge gate run.
extends: base
merge_gate_run: final-review
steps:
  - name: final-review
    after: publish
    run: review.sh
`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	inherits, _ := loaded.Pipeline("inherits")
	moves, _ := loaded.Pipeline("moves")
	if inherits.MergeGateRun != "merge-gate" || moves.MergeGateRun != "final-review" {
		t.Fatalf("merge gate runs start at %q and %q", inherits.MergeGateRun, moves.MergeGateRun)
	}
	gate, _ := moves.MergeGate()
	if got := stepNames(gate); got != "checkout final-review merge-gate merge" {
		t.Fatalf("merge gate run: %s", got)
	}
}

func TestTheMergeGateRunIsCheckedWhenTheFactoryLoads(t *testing.T) {
	approve := "  - name: approve\n    gate:\n      message: Go on?\n"
	cases := []struct {
		name, pipeline, want string
	}{
		{"steps after the merge", mergingPipeline + "  - name: tail\n    run: \"true\"\n", ""},
		{"merging without one", strings.Replace(mergingPipeline, "merge_gate_run: merge-gate\n", "", 1), "step merge: a pipeline merges only in its merge gate run"},
		{"merging before its start", strings.Replace(mergingPipeline, "merge_gate_run: merge-gate", "merge_gate_run: tail", 1) + "  - name: tail\n    run: \"true\"\n", "step merge: a pipeline merges only in its merge gate run"},
		{"an unknown start", strings.Replace(mergingPipeline, "merge_gate_run: merge-gate", "merge_gate_run: judge", 1), `merge_gate_run: no step is named "judge"`},
		{"no checkout before it", strings.Replace(mergingPipeline, "name: checkout", "name: clone", 1), "the merge gate run starts with the checkout step"},
		{"starting at checkout", strings.Replace(mergingPipeline, "merge_gate_run: merge-gate", "merge_gate_run: checkout", 1), "the merge gate run starts with the checkout step"},
		{"a gate in it", strings.Replace(mergingPipeline, "  - name: merge\n", approve+"  - name: merge\n", 1), "step approve: a gate cannot be in the merge gate run"},
		{"a gate just before it", strings.Replace(mergingPipeline, "  - name: merge-gate\n", approve+"  - name: merge-gate\n", 1), "step approve: a gate cannot be the last step before the merge gate run"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := FromSources(mergeGateFactory(tc.pipeline, nil))
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("FromSources() = %v, want it to load", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Fatalf("FromSources() = %v, want %q", err, tc.want)
			}
		})
	}
}
