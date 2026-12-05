package factory

import (
	"testing"

	"github.com/LeonBerner/jidoka/internal/protocol"
	"github.com/LeonBerner/jidoka/internal/runner"
)

func TestMergePolicyComesFromThePipelinesMergeStep(t *testing.T) {
	cases := []struct {
		name string
		run  string
		want protocol.MergePolicy
		ok   bool
	}{
		{"default pipeline", "jidoka merge --without-review --require-gate", protocol.MergePolicy{WithoutReview: true, RequireGate: true}, true},
		{"review pipeline", "jidoka merge --require-gate", protocol.MergePolicy{RequireGate: true}, true},
		{"bare", "jidoka merge", protocol.MergePolicy{}, true},
		{"explicit values", "jidoka merge --without-review=true --require-gate=false", protocol.MergePolicy{WithoutReview: true}, true},
		{"observe mode", "JIDOKA_AUTO_MERGE=false jidoka merge --without-review --require-gate", protocol.MergePolicy{WithoutReview: true, RequireGate: true, Observe: true}, true},
		{"other assignment", "FOO=bar jidoka merge", protocol.MergePolicy{}, true},
		{"chained command", "jidoka merge && true", protocol.MergePolicy{}, false},
		{"script", "merge.sh", protocol.MergePolicy{}, false},
		{"other subcommand", "jidoka push", protocol.MergePolicy{}, false},
		{"unknown flag", "jidoka merge --force", protocol.MergePolicy{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			preset := Preset{Steps: []runner.Step{{Name: "work", Run: "claude -p"}, {Name: "merge", Run: tc.run}}}
			got, ok := preset.MergePolicy()
			if ok != tc.ok || got != tc.want {
				t.Fatalf("MergePolicy() = %+v, %v; want %+v, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestAPipelineWithoutAMergeStepHasNoMergePolicy(t *testing.T) {
	preset := Preset{Steps: []runner.Step{{Name: "implement", Run: "claude -p"}, {Name: "publish", Run: "publish.sh"}}}
	if policy, ok := preset.MergePolicy(); ok {
		t.Fatalf("MergePolicy() = %+v, true; want none", policy)
	}
}
