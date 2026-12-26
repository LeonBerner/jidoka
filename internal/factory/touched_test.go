package factory

import (
	"maps"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
)

func touchedFactory() map[string]string {
	return map[string]string{
		"agents/implement.md":    "---\nharness: claude\n---\nMake the change.\n",
		"agents/review.md":       "---\nharness: codex\n---\nReview the branch.\n",
		"pipelines/default.yaml": "description: Make the change.\nsteps:\n  - name: implement\n    agent: implement\n",
		"pipelines/review.yaml":  "description: Review the change.\nsteps:\n  - name: review\n    run: review.sh\n",
		"pipelines/lint.yaml":    "description: Lint the code.\nsteps:\n  - name: lint\n    run: go vet ./...\n",
		"scripts/review.sh":      "#!/bin/sh\ntsune agent review\n",
		"scripts/unused.sh":      "#!/bin/sh\necho unused\n",
		"prompts/plan.md":        "Write a plan.\n",
		"automations/nightly.md": nightly,
	}
}

func TestTouchedNamesThePipelinesAChangeCouldRunDifferently(t *testing.T) {
	live := mustFromSources(t, touchedFactory())
	for _, test := range []struct {
		name   string
		change func(files map[string]string)
		want   []string
	}{
		{"nothing", func(map[string]string) {}, nil},
		{"an agent a step runs", func(files map[string]string) {
			files["agents/implement.md"] = "---\nharness: claude\nmodel: opus\n---\nMake the change.\n"
		}, []string{"default"}},
		{"an agent a script runs", func(files map[string]string) {
			files["agents/review.md"] = "---\nharness: claude\n---\nReview the branch.\n"
		}, []string{"review"}},
		{"a script a step names", func(files map[string]string) {
			files["scripts/review.sh"] = "#!/bin/sh\nset -e\ntsune agent review\n"
		}, []string{"review"}},
		{"a script no step names", func(files map[string]string) {
			files["scripts/unused.sh"] = "#!/bin/sh\necho still unused\n"
		}, nil},
		{"a script that now runs an agent", func(files map[string]string) {
			files["scripts/review.sh"] = "#!/bin/sh\ntsune agent implement\n"
		}, []string{"review"}},
		{"a pipeline's own file", func(files map[string]string) {
			files["pipelines/lint.yaml"] = "description: Lint the code.\nsteps:\n  - name: lint\n    run: staticcheck ./...\n"
		}, []string{"lint"}},
		{"a new pipeline", func(files map[string]string) {
			files["pipelines/docs.yaml"] = "description: Write the docs.\nsteps:\n  - name: docs\n    run: make docs\n"
		}, []string{"docs"}},
		{"a removed pipeline", func(files map[string]string) {
			delete(files, "pipelines/lint.yaml")
		}, nil},
		{"a prompt", func(files map[string]string) {
			files["prompts/plan.md"] = "Write a short plan.\n"
		}, []string{"default", "review"}},
		{"a new skill", func(files map[string]string) {
			files["skills/tidy/SKILL.md"] = "---\nname: tidy\ndescription: Tidy the code.\n---\nTidy it.\n"
		}, []string{"default", "review"}},
		{"a project overlay", func(files map[string]string) {
			files["projects/owner/repo/prompts/plan.md"] = "Plan for this repository.\n"
		}, []string{"default", "review"}},
		{"an automation alone", func(files map[string]string) {
			files["automations/nightly.md"] = "---\nschedule: \"0 7 * * 1\"\ntimezone: UTC\nrepo: owner/repo\npipeline: default\n---\nCheck the repo.\n"
		}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			files := maps.Clone(touchedFactory())
			test.change(files)
			if got := Touched(live, mustFromSources(t, files)); !slices.Equal(got, test.want) {
				t.Fatalf("touched = %v, want %v", got, test.want)
			}
		})
	}
}

func TestReadLayersReadsFilesThatDoNotLoad(t *testing.T) {
	files := touchedFactory()
	files["pipelines/lint.yaml"] = "description: [not closed\n"
	directory := writeFiles(t, files)
	if _, err := loadAlone(directory); err == nil {
		t.Fatal("a pipeline that does not parse loaded")
	}
	layers, err := ReadLayers(fstest.MapFS{}, Folder{Path: directory})
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(layers.Sources, files) {
		t.Fatalf("sources = %v", layers.Sources)
	}
}

func TestPipelineEqualComparesEveryFieldItsFileSets(t *testing.T) {
	two := 2
	minute := time.Minute
	base := func() Pipeline {
		return Pipeline{
			Name:        "deploy",
			Description: "Deploy.",
			Inputs:      map[string]Input{"environment": {Description: "Where to."}},
			OnMerge:     []TriggerSpec{{Pipeline: "announce", Vars: map[string]string{"channel": "ops"}}},
			Retry:       Retry{RunFailed: RetryPolicy{Retries: &two, Backoff: &minute}},
			Steps: []runnerv1.Step{
				{Name: "checkout", Run: "checkout.sh"},
				{Name: "approve", Gate: &runnerv1.Gate{Message: "Promote?", TimeoutMillis: (24 * time.Hour).Milliseconds(), Details: "smoke.md"}},
				{Name: "release", Trigger: &runnerv1.Trigger{Pipeline: "release", Vars: map[string]string{"environment": "staging"}}},
			},
		}
	}
	if !base().Equal(base()) {
		t.Fatal("pipelines whose pointers differ but hold equal values are not equal")
	}
	three := 3
	for name, change := range map[string]func(*Pipeline){
		"gate message":      func(p *Pipeline) { p.Steps[1].Gate.Message = "Promote now?" },
		"gate timeout":      func(p *Pipeline) { p.Steps[1].Gate.TimeoutMillis = (12 * time.Hour).Milliseconds() },
		"gate details":      func(p *Pipeline) { p.Steps[1].Gate.Details = "other.md" },
		"no gate":           func(p *Pipeline) { p.Steps[1].Gate = nil },
		"trigger pipeline":  func(p *Pipeline) { p.Steps[2].Trigger.Pipeline = "release-v2" },
		"trigger vars":      func(p *Pipeline) { p.Steps[2].Trigger.Vars = map[string]string{"environment": "production"} },
		"no trigger":        func(p *Pipeline) { p.Steps[2].Trigger = nil },
		"on_merge pipeline": func(p *Pipeline) { p.OnMerge[0].Pipeline = "announce-v2" },
		"on_merge vars":     func(p *Pipeline) { p.OnMerge[0].Vars = map[string]string{"channel": "dev"} },
		"on_merge sample":   func(p *Pipeline) { p.OnMerge[0].Sample = new(float64) },
		"no on_merge":       func(p *Pipeline) { p.OnMerge = nil },
		"input default": func(p *Pipeline) {
			p.Inputs = map[string]Input{"environment": {Description: "Where to.", Default: new(string)}}
		},
		"retries":               func(p *Pipeline) { p.Retry.RunFailed.Retries = &three },
		"no backoff":            func(p *Pipeline) { p.Retry.RunFailed.Backoff = nil },
		"protected paths":       func(p *Pipeline) { p.PushGuard.Protect = []string{"deploy/**"} },
		"no protected paths":    func(p *Pipeline) { p.PushGuard.Protect = []string{} },
		"allowed paths":         func(p *Pipeline) { p.PushGuard.Allow = []string{"go.sum"} },
		"file limit":            func(p *Pipeline) { p.PushGuard.MaxFiles = &three },
		"byte limit":            func(p *Pipeline) { p.PushGuard.MaxBytes = new(int64) },
		"scanner":               func(p *Pipeline) { p.PushGuard.Scanner = new(string) },
		"isolation":             func(p *Pipeline) { p.Isolation = runnerv1.IsolationContainer },
		"queue timeout":         func(p *Pipeline) { p.QueueTimeout = time.Hour },
		"merge gate run":        func(p *Pipeline) { p.MergeGateRun = "approve" },
		"send back step":        func(p *Pipeline) { p.SendBackTo = map[string]string{"approve": "checkout"} },
		"runs_on":               func(p *Pipeline) { p.RunsOn = []string{"gpu"} },
		"a step's idle timeout": func(p *Pipeline) { p.Steps[0].IdleTimeoutMillis = time.Minute.Milliseconds() },
	} {
		changed := base()
		change(&changed)
		if base().Equal(changed) {
			t.Errorf("a change to the %s is not seen", name)
		}
	}
}

func mustFromSources(t *testing.T, files map[string]string) *Factory {
	t.Helper()
	loaded, err := FromSources(files)
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}
