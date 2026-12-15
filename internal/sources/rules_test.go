package sources

import (
	"testing"

	"github.com/LeonBerner/jidoka/internal/tracker"
)

// A pipeline:<name> label chooses an assignment's pipeline when someone who
// may start jobs put it on. The prefix matches in any case and the name is
// trimmed. Labels that disagree, name nothing, or were put on by anyone else
// choose none, and say why. With no such label the source's default runs.
func TestAPipelineLabelChoosesThePipeline(t *testing.T) {
	rules := TrackerRules{AllowedUsers: []string{"alice"}, DefaultPipeline: "default"}
	by := func(who string, names ...string) []tracker.Label {
		labels := make([]tracker.Label, len(names))
		for i, name := range names {
			labels[i] = tracker.Label{Name: name, By: who}
		}
		return labels
	}
	for _, test := range []struct {
		name      string
		labels    []tracker.Label
		pipeline  string
		fromLabel bool
		reason    string
	}{
		{"no labels", nil, "default", false, ""},
		{"other labels", by("eve", "bug", "pipelines:deploy", "backend"), "default", false, ""},
		{"mixed case and spaces", by("alice", "feature", " Pipeline: spec-and-build "), "spec-and-build", true, ""},
		{"upper case", by("alice", "PIPELINE:cross-model-review"), "cross-model-review", true, ""},
		{"labels that agree", by("alice", "pipeline:spec-and-build", "pipeline:spec-and-build"), "spec-and-build", true, ""},
		{"labels that disagree", by("alice", "pipeline:spec-and-build", "pipeline:cross-model-review"), "", true,
			`multiple conflicting pipeline labels ("cross-model-review", "spec-and-build")`},
		{"no name", by("alice", "pipeline:   "), "", true, `label "pipeline:" does not name a pipeline`},
		{"put on by someone not allowed", append(by("alice", "jidoka"), by("eve", "pipeline:deploy")...), "", true,
			`label "pipeline:deploy" was not put on by someone who may start jobs`},
		{"put on by no one known", by("", "pipeline:deploy"), "", true, `label "pipeline:deploy" was not put on by someone who may start jobs`},
	} {
		t.Run(test.name, func(t *testing.T) {
			pipeline, fromLabel, reason := rules.Pipeline(tracker.Assignment{Labels: test.labels})
			if pipeline != test.pipeline || fromLabel != test.fromLabel || reason != test.reason {
				t.Fatalf("Pipeline = (%q, %v, %q), want (%q, %v, %q)", pipeline, fromLabel, reason, test.pipeline, test.fromLabel, test.reason)
			}
		})
	}
}
