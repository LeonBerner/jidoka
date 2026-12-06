package factory

import (
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

func TestMergePolicyComesFromThePipelinesMergeStep(t *testing.T) {
	cases := []struct {
		name string
		run  string
		want runnerv1.MergePolicy
		ok   bool
	}{
		{"default pipeline", "jidoka merge --without-review --require-gate", runnerv1.MergePolicy{WithoutReview: true, RequireGate: true}, true},
		{"review pipeline", "jidoka merge --require-gate", runnerv1.MergePolicy{RequireGate: true}, true},
		{"bare", "jidoka merge", runnerv1.MergePolicy{}, true},
		{"explicit values", "jidoka merge --without-review=true --require-gate=false", runnerv1.MergePolicy{WithoutReview: true}, true},
		{"observe mode", "JIDOKA_AUTO_MERGE=false jidoka merge --without-review --require-gate", runnerv1.MergePolicy{WithoutReview: true, RequireGate: true, Observe: true}, true},
		{"other assignment", "FOO=bar jidoka merge", runnerv1.MergePolicy{}, true},
		{"chained command", "jidoka merge && true", runnerv1.MergePolicy{}, false},
		{"script", "merge.sh", runnerv1.MergePolicy{}, false},
		{"other subcommand", "jidoka push", runnerv1.MergePolicy{}, false},
		{"unknown flag", "jidoka merge --force", runnerv1.MergePolicy{}, false},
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
