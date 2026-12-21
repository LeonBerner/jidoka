package sources

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/forge/forgetest"
	"github.com/LeonBerner/jidoka/internal/tracker"
)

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

func TestABaseLabelChoosesTheBaseBranch(t *testing.T) {
	may := func(user tracker.User) (bool, error) { return user.ID == "alice", nil }
	by := func(who string, names ...string) []tracker.Label {
		labels := make([]tracker.Label, len(names))
		for i, name := range names {
			labels[i] = tracker.Label{Name: name, By: tracker.User{ID: who}}
		}
		return labels
	}
	for _, test := range []struct {
		name   string
		labels []tracker.Label
		branch string
		reason string
	}{
		{"no labels", nil, "", ""},
		{"other labels", by("eve", "bug", "baseline", "pipeline:deploy"), "", ""},
		{"one label", by("alice", "base:release/1.2"), "release/1.2", ""},
		{"the prefix in any case", by("alice", "BASE:Release/1.2"), "Release/1.2", ""},
		{"spaces around the name", by("alice", " Base:  release/1.2 "), "release/1.2", ""},
		{"no name", by("alice", "base:  "), "", `label "base:" does not name a base branch`},
		{"labels that agree", by("alice", "base:release/1.2", "Base:release/1.2"), "release/1.2", ""},
		{"labels that disagree", by("alice", "base:release/1.2", "base:main"), "",
			`multiple conflicting base branch labels ("main", "release/1.2")`},
		{"put on by someone not allowed", append(by("alice", "jidoka"), by("eve", "base:release/1.2")...), "",
			`label "base:release/1.2" was not put on by someone who may start jobs`},
	} {
		t.Run(test.name, func(t *testing.T) {
			branch, reason, err := TrackerRules{}.BaseBranch(tracker.Assignment{Labels: test.labels}, may)
			if err != nil || branch != test.branch || reason != test.reason {
				t.Fatalf("BaseBranch = (%q, %q, %v), want (%q, %q)", branch, reason, err, test.branch, test.reason)
			}
		})
	}
}

func TestThePollerStartsOnTheLabelledBaseBranchOrSaysOnceWhyNot(t *testing.T) {
	p := newFakePolling(t)
	host := forgetest.New()
	host.SetBranch("owner/repo", "release/1.2", "c1")
	host.SetBranch("owner/repo", "release/2.0", "c2")
	p.poller.Intake.SetForges(host.Forges())
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	labelled := func(id, by string, names ...string) {
		p.tracker.assign(id, "ENG", "octo", p.now)
		p.tracker.edit(id, func(issue *tracker.Assignment) {
			issue.Labels = nil
			for _, name := range names {
				issue.Labels = append(issue.Labels, tracker.Label{Name: name, By: tracker.User{ID: by}})
			}
			issue.UpdatedAt = p.now
		})
	}
	labelled("release", "octo", "base:release/1.2")
	labelled("plain", "octo")
	labelled("missing", "octo", "base:release/9.9")
	labelled("invalid", "octo", "base:-x")
	labelled("outsider", "mallory", "base:release/1.2")
	p.poll(t)

	told := map[string]string{
		"missing":  `owner/repo has no branch "release/9.9"`,
		"invalid":  `label "base:-x" does not name a valid branch`,
		"outsider": `label "base:release/1.2" was not put on by someone who may start jobs`,
	}
	check := func(when string) {
		t.Helper()
		for id, reason := range told {
			if comments := p.tracker.comments(id); len(comments) != 1 || !strings.Contains(comments[0], reason) || !strings.Contains(comments[0], "`base:<branch>` label") {
				t.Fatalf("%s: %s was told %q, want once %q", when, id, comments, reason)
			}
		}
	}
	check("first poll")
	bases := func() map[string]string {
		found := map[string]string{}
		for _, job := range p.jobs(t) {
			found[job.Title] = job.BaseBranch
		}
		return found
	}
	if got, want := bases(), map[string]string{"Fix release": "release/1.2", "Fix plain": ""}; !maps.Equal(got, want) {
		t.Fatalf("base branches = %q, want %q", got, want)
	}

	p.now = p.now.Add(time.Minute)
	for id := range told {
		p.tracker.edit(id, func(issue *tracker.Assignment) { issue.UpdatedAt = p.now })
	}
	p.poll(t)
	check("an edit")

	p.now = p.now.Add(time.Minute)
	labelled("missing", "octo", "base:release/2.0")
	p.poll(t)
	if got := bases()["Fix missing"]; got != "release/2.0" {
		t.Fatalf("after the label was fixed, base branch = %q, want release/2.0", got)
	}
}

func TestAForgeErrorAboutTheBaseBranchStartsNothingAndSaysNothing(t *testing.T) {
	p := newFakePolling(t)
	host := forgetest.New()
	failing := true
	host.BranchExistsFunc = func(context.Context, forge.RepoRef, string) (bool, error) {
		if failing {
			return false, forge.Classify(forge.Transient, errors.New("the forge is down"))
		}
		return true, nil
	}
	p.poller.Intake.SetForges(host.Forges())
	p.poll(t)
	p.now = p.now.Add(time.Minute)
	p.tracker.assign("release", "ENG", "octo", p.now)
	p.tracker.edit("release", func(issue *tracker.Assignment) {
		issue.Labels = []tracker.Label{{Name: "base:release/1.2", By: tracker.User{ID: "octo"}}}
	})
	if err := p.poller.Poll(t.Context()); err == nil || !strings.Contains(err.Error(), "the forge is down") {
		t.Fatalf("Poll = %v, want the forge's error", err)
	}
	if jobs, comments := p.jobs(t), p.tracker.comments("release"); len(jobs) != 0 || len(comments) != 0 {
		t.Fatalf("jobs = %+v, comments = %q, want none", jobs, comments)
	}
	failing = false
	p.poll(t)
	if jobs := p.jobs(t); len(jobs) != 1 || jobs[0].BaseBranch != "release/1.2" {
		t.Fatalf("jobs = %+v, want one on release/1.2 at the next poll", jobs)
	}
}
