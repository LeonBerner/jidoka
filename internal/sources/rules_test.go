package sources

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

// A pipeline:<name> label chooses an assignment's pipeline when someone who
// may start jobs put it on. The prefix matches in any case and the name is
// trimmed. Labels that disagree, name nothing, or were put on by anyone else
// choose none, and say why. With no such label the source's default runs.
func TestAPipelineLabelChoosesThePipeline(t *testing.T) {
	rules := TrackerRules{DefaultPipeline: "default"}
	may := func(user tracker.User) (bool, error) { return user.ID == "alice", nil }
	by := func(who string, names ...string) []tracker.Label {
		labels := make([]tracker.Label, len(names))
		for i, name := range names {
			labels[i] = tracker.Label{Name: name, By: tracker.User{ID: who}}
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
			pipeline, fromLabel, reason, err := rules.Pipeline(tracker.Assignment{Labels: test.labels}, may)
			if err != nil || pipeline != test.pipeline || fromLabel != test.fromLabel || reason != test.reason {
				t.Fatalf("Pipeline = (%q, %v, %q), want (%q, %v, %q)", pipeline, fromLabel, reason, test.pipeline, test.fromLabel, test.reason)
			}
		})
	}
}

// The Poller runs the pipeline a label chooses, with its inputs' defaults. An issue whose label
// chooses one it cannot run starts nothing and is told why once each time it is handed over;
// an issue someone not allowed handed over, or whose job started, is told nothing. A fixed
// label, or a reload that adds the pipeline, starts the job on a later poll.
func TestThePollerRunsTheLabelledPipelineOrSaysOnceWhyNot(t *testing.T) {
	p := newFakePolling(t)
	region := "us-east-1"
	known := map[string]factory.Pipeline{
		"default":        {Name: "default"},
		"spec-and-build": {Name: "spec-and-build", Inputs: map[string]factory.Input{"region": {Default: &region}}},
		"deploy":         {Name: "deploy", Inputs: map[string]factory.Input{"target": {}, "environment": {}}},
	}
	reload := func() {
		p.poller.Intake.Update("default", []string{"owner/repo"}, func(name string) (factory.Pipeline, bool) {
			pipeline, ok := known[name]
			return pipeline, ok
		})
	}
	reload()
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	labelled := func(id, actor string, names ...string) {
		p.tracker.assign(id, "ENG", actor, p.now)
		p.tracker.edit(id, func(issue *tracker.Assignment) {
			issue.Labels = nil
			for _, name := range names {
				issue.Labels = append(issue.Labels, tracker.Label{Name: name, By: tracker.User{ID: actor}})
			}
			issue.UpdatedAt = p.now
		})
	}
	labelled("spec", "octo", "pipeline:spec-and-build")
	labelled("unknown", "octo", "pipeline:does-not-exist")
	labelled("inputs", "octo", "pipeline:deploy")
	labelled("conflict", "octo", "pipeline:spec-and-build", "pipeline:deploy")
	labelled("later", "octo", "pipeline:later")
	labelled("outsider", "mallory", "pipeline:does-not-exist")
	p.poll(t)

	told := map[string]string{
		"unknown":  `pipeline "does-not-exist" does not exist`,
		"inputs":   `pipeline "deploy" declares required inputs (environment, target) with no default`,
		"conflict": `multiple conflicting pipeline labels ("deploy", "spec-and-build")`,
		"later":    `pipeline "later" does not exist`,
	}
	check := func(when string) {
		t.Helper()
		for id, reason := range told {
			if comments := p.tracker.comments(id); len(comments) != 1 || !strings.Contains(comments[0], reason) || !strings.Contains(comments[0], "`pipeline:<name>` label") {
				t.Fatalf("%s: %s was told %q, want once %q", when, id, comments, reason)
			}
		}
		if told := p.tracker.told["outsider"]; len(told) != 0 {
			t.Fatalf("%s: outsider was told %q", when, told)
		}
		if told := p.tracker.told["spec"]; !slices.Equal(told, []string{"start"}) {
			t.Fatalf("%s: spec was told %q, want only its start", when, told)
		}
	}
	check("first poll")
	if jobs := p.jobs(t); len(jobs) != 1 || jobs[0].Title != "Fix spec" || jobs[0].Agent != "spec-and-build" || jobs[0].Vars["region"] != region {
		t.Fatalf("jobs = %+v, want spec on spec-and-build with its region", jobs)
	}

	// Edits after the handover, such as a comment or labels that now disagree on the issue
	// whose job started, tell no one again.
	p.now = p.now.Add(time.Minute)
	for _, id := range []string{"spec", "unknown", "inputs", "conflict", "later", "outsider"} {
		p.tracker.edit(id, func(issue *tracker.Assignment) { issue.UpdatedAt = p.now })
	}
	p.tracker.edit("spec", func(issue *tracker.Assignment) {
		issue.Labels = append(issue.Labels, tracker.Label{Name: "pipeline:deploy", By: tracker.User{ID: "octo"}})
	})
	p.poll(t)
	check("an edit")

	p.now = p.now.Add(time.Minute)
	labelled("unknown", "octo", "pipeline:spec-and-build")
	known["later"] = factory.Pipeline{Name: "later"}
	reload()
	p.tracker.edit("later", func(issue *tracker.Assignment) { issue.UpdatedAt = p.now })
	p.poll(t)
	agents := map[string]string{}
	for _, job := range p.jobs(t) {
		agents[job.Title] = job.Agent
	}
	if want := map[string]string{"Fix spec": "spec-and-build", "Fix unknown": "spec-and-build", "Fix later": "later"}; !maps.Equal(agents, want) {
		t.Fatalf("jobs = %q, want %q", agents, want)
	}
}
