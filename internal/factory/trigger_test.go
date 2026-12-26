package factory

import (
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/step/contract"
)

func TestTriggerStepsParseAndInherit(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"agents/work.md": "---\nharness: claude\n---\nWork.\n",
		"pipelines/gpu-tests.yaml": `description: Run GPU test suite.
steps:
  - name: test
    run: echo gpu
`,
		"pipelines/deploy.yaml": `description: Deploy to an environment.
inputs:
  environment:
    description: Target environment
  release_tag:
    description: Optional tag
    default: ""
steps:
  - name: deploy
    run: echo deploy
`,
		"pipelines/default.yaml": `description: Build and trigger downstream jobs.
harness: claude
model: sonnet
inputs:
  environment:
    description: Inherited environment
    default: staging
steps:
  - name: build
    run: echo build
  - name: run-gpu
    trigger: gpu-tests
  - name: deploy-default
    trigger:
      pipeline: deploy
  - name: deploy-explicit
    trigger:
      pipeline: deploy
      vars:
        environment: production
        release_tag: v1.2.3
`,
		"pipelines/staging-only.yaml": `extends: default
steps:
  - name: deploy-explicit
    trigger:
      vars:
        environment: staging
  - name: extra-gpu
    after: build
    trigger: gpu-tests
`,
	})

	loaded, err := loadAlone(dir)
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	def := loaded.Pipelines["default"]
	if len(def.Steps) != 4 {
		t.Fatalf("default steps = %d, want 4", len(def.Steps))
	}
	if got := def.Steps[1].Trigger; got == nil || got.Pipeline != "gpu-tests" || len(got.Vars) != 0 {
		t.Fatalf("shorthand trigger = %+v, want pipeline=gpu-tests", got)
	}
	if def.Steps[1].Harness != "" || def.Steps[1].Model != "" {
		t.Fatalf("trigger step should not inherit harness/model: %+v", def.Steps[1])
	}
	if got := def.Steps[2].Trigger; got == nil || got.Pipeline != "deploy" || len(got.Vars) != 0 {
		t.Fatalf("parent-input trigger = %+v", got)
	}
	if got := def.Steps[3].Trigger; got == nil || got.Pipeline != "deploy" || !maps.Equal(got.Vars, map[string]string{"environment": "production", "release_tag": "v1.2.3"}) {
		t.Fatalf("explicit-vars trigger = %+v", got)
	}

	overridden := def.WithAgentOptions(contract.AgentOptions{Harness: "codex", Model: "gpt-5"})
	if overridden.Steps[1].Harness != "" || overridden.Steps[1].Model != "" || overridden.Steps[1].Trigger == nil {
		t.Fatalf("WithAgentOptions mutated trigger step: %+v", overridden.Steps[1])
	}
	overridden.Steps[3].Trigger.Vars["environment"] = "mutated"
	if def.Steps[3].Trigger.Vars["environment"] != "production" {
		t.Fatalf("WithAgentOptions aliased trigger vars map")
	}

	child := loaded.Pipelines["staging-only"]
	if len(child.Steps) != 5 {
		t.Fatalf("staging-only steps = %d, want 5", len(child.Steps))
	}
	if child.Steps[1].Name != "extra-gpu" || child.Steps[1].Trigger == nil || child.Steps[1].Trigger.Pipeline != "gpu-tests" {
		t.Fatalf("inserted trigger step = %+v", child.Steps[1])
	}
	if got := child.Steps[4].Trigger; got == nil || got.Pipeline != "deploy" || got.Vars["environment"] != "staging" || got.Vars["release_tag"] != "v1.2.3" {
		t.Fatalf("merged trigger vars = %+v", got)
	}
}

func TestOnMergeParsesAndInherits(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"pipelines/deploy.yaml": `description: Deploy a merged commit.
inputs:
  environment:
    description: Target environment
  region:
    description: Optional region
    default: us-east-1
steps:
  - name: deploy
    run: echo deploy
`,
		"pipelines/notify.yaml": `description: Notify release channel.
steps:
  - name: notify
    run: echo notify
`,
		"pipelines/single.yaml": `description: Single on_merge mapping.
inputs:
  environment:
    description: Inherited env
    default: staging
on_merge:
  pipeline: deploy
  sample: 0.2
steps:
  - name: build
    run: echo build
`,
		"pipelines/multi.yaml": `description: Multi-target on_merge list.
on_merge:
  - pipeline: deploy
    vars:
      environment: staging
  - pipeline: deploy
    vars:
      environment: production
      region: eu-west-1
  - pipeline: notify
steps:
  - name: build
    run: echo build
`,
		"pipelines/child-inherit.yaml": `extends: single
`,
		"pipelines/child-replace.yaml": `extends: multi
on_merge:
  pipeline: notify
`,
		"pipelines/child-clear-list.yaml": `extends: single
on_merge: []
`,
		"pipelines/child-clear-null.yaml": `extends: single
on_merge: null
`,
	})

	loaded, err := loadAlone(dir)
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	single := loaded.Pipelines["single"]
	if len(single.OnMerge) != 1 || single.OnMerge[0].Pipeline != "deploy" || len(single.OnMerge[0].Vars) != 0 {
		t.Fatalf("single.OnMerge = %+v", single.OnMerge)
	}

	if sample := single.OnMerge[0].Sample; sample == nil || *sample != 0.2 {
		t.Fatalf("single.OnMerge[0].Sample = %v, want 0.2", sample)
	}

	multi := loaded.Pipelines["multi"]
	if len(multi.OnMerge) != 3 {
		t.Fatalf("multi.OnMerge len = %d, want 3", len(multi.OnMerge))
	}
	if multi.OnMerge[0].Pipeline != "deploy" || !maps.Equal(multi.OnMerge[0].Vars, map[string]string{"environment": "staging"}) {
		t.Fatalf("multi.OnMerge[0] = %+v", multi.OnMerge[0])
	}
	if multi.OnMerge[1].Pipeline != "deploy" || !maps.Equal(multi.OnMerge[1].Vars, map[string]string{"environment": "production", "region": "eu-west-1"}) {
		t.Fatalf("multi.OnMerge[1] = %+v", multi.OnMerge[1])
	}
	if multi.OnMerge[2].Pipeline != "notify" || len(multi.OnMerge[2].Vars) != 0 || multi.OnMerge[2].Sample != nil {
		t.Fatalf("multi.OnMerge[2] = %+v", multi.OnMerge[2])
	}

	overridden := multi.WithAgentOptions(contract.AgentOptions{Harness: "claude", Model: "sonnet"})
	overridden.OnMerge[0].Vars["environment"] = "mutated"
	if multi.OnMerge[0].Vars["environment"] != "staging" {
		t.Fatalf("WithAgentOptions aliased OnMerge vars map")
	}

	inherited := loaded.Pipelines["child-inherit"]
	if len(inherited.OnMerge) != 1 || inherited.OnMerge[0].Pipeline != "deploy" || inherited.OnMerge[0].Sample == nil || *inherited.OnMerge[0].Sample != 0.2 {
		t.Fatalf("child-inherit.OnMerge = %+v", inherited.OnMerge)
	}

	replaced := loaded.Pipelines["child-replace"]
	if len(replaced.OnMerge) != 1 || replaced.OnMerge[0].Pipeline != "notify" {
		t.Fatalf("child-replace.OnMerge = %+v", replaced.OnMerge)
	}

	if got := loaded.Pipelines["child-clear-list"].OnMerge; len(got) != 0 {
		t.Fatalf("child-clear-list.OnMerge = %+v, want empty", got)
	}
	if got := loaded.Pipelines["child-clear-null"].OnMerge; len(got) != 0 {
		t.Fatalf("child-clear-null.OnMerge = %+v, want empty", got)
	}
}

func TestASampleStartsItsShareOfJobsAndAlwaysTheSameOnes(t *testing.T) {
	rate := func(value float64) *float64 { return &value }
	const jobs = 10_000
	started := map[string]int{}
	for i := range jobs {
		id := fmt.Sprintf("j_%d", i)
		if !(TriggerSpec{Pipeline: "docs"}).Samples(id) || !(TriggerSpec{Pipeline: "docs", Sample: rate(1)}).Samples(id) {
			t.Fatalf("job %s does not start an entry with no sample, or with sample 1", id)
		}
		if (TriggerSpec{Pipeline: "docs", Sample: rate(0)}).Samples(id) {
			t.Fatalf("job %s starts an entry with sample 0", id)
		}
		fifth := TriggerSpec{Pipeline: "docs", Sample: rate(0.2)}.Samples(id)
		if fifth != (TriggerSpec{Pipeline: "docs", Sample: rate(0.2), Vars: map[string]string{"a": "b"}}).Samples(id) {
			t.Fatalf("job %s got two answers from one pipeline and rate", id)
		}
		if fifth && !(TriggerSpec{Pipeline: "docs", Sample: rate(0.5)}).Samples(id) {
			t.Fatalf("job %s starts at 0.2 and not at 0.5", id)
		}
		other := TriggerSpec{Pipeline: "audit", Sample: rate(0.2)}.Samples(id)
		if fifth {
			started["docs"]++
		}
		if other {
			started["audit"]++
		}
		if fifth && other {
			started["both"]++
		}
	}
	for name, want := range map[string]int{"docs": jobs / 5, "audit": jobs / 5, "both": jobs / 25} {
		if got := started[name]; got < want*8/10 || got > want*12/10 {
			t.Errorf("%s started %d of %d jobs, want about %d", name, got, jobs, want)
		}
	}
}

func TestInheritedRequiredInputsResolveVarsAndValidCases(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"pipelines/deploy.yaml": `description: Deploy target.
inputs:
  environment:
    description: Required target environment
  notes:
    description: Optional notes
    default: ""
steps:
  - name: deploy
    run: true
`,
		"pipelines/middle.yaml": `description: Middle pipeline inheriting environment to deploy.
inputs:
  environment:
    default: staging
  notes:
    default: ""
on_merge:
  pipeline: deploy
steps:
  - name: work
    run: true
`,
		"pipelines/default.yaml": `description: Default pipeline with trigger and optional non-empty default.
inputs:
  environment:
    default: staging
  notes:
    default: ""
steps:
  - name: build
    run: true
  - name: kick
    trigger: deploy
`,
		"pipelines/entry-chained.yaml": `description: Chained entry inheriting environment through middle to deploy.
inputs:
  environment:
    default: dev
steps:
  - name: kick
    trigger: middle
`,
		"pipelines/entry-uses-middle-default.yaml": `description: Entry without environment relies on middle non-empty default.
steps:
  - name: kick
    trigger: middle
`,
		"pipelines/explicit-override.yaml": `description: Empty default is allowed when explicit trigger vars satisfy required input.
inputs:
  environment:
    default: ""
steps:
  - name: kick
    trigger:
      pipeline: deploy
      vars:
        environment: production
`,
		"pipelines/child-extends.yaml": `extends: default
`,
		"pipelines/child-cleared.yaml": `extends: middle
on_merge: []
inputs:
  environment:
    default: ""
`,
	})

	loaded, err := loadAlone(dir)
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if err := loaded.Validate("default", []string{"owner/repo"}); err != nil {
		t.Fatalf("Validate(default) unexpected error: %v", err)
	}

	for _, pipelineName := range []string{"default", "middle", "entry-chained", "child-extends"} {
		pipeline, ok := loaded.Pipeline(pipelineName)
		if !ok {
			t.Fatalf("Pipeline(%q) not found", pipelineName)
		}
		if len(pipeline.RequiredInputs()) != 0 {
			t.Fatalf("%s.RequiredInputs() = %v, want empty", pipelineName, pipeline.RequiredInputs())
		}
		resolved, err := pipeline.ResolveVars(nil)
		if err != nil {
			t.Fatalf("%s.ResolveVars(nil) unexpected err = %v", pipelineName, err)
		}
		if resolved["environment"] == "" {
			t.Fatalf("%s.ResolveVars(nil) resolved empty environment", pipelineName)
		}
		resolved, err = pipeline.ResolveVars(map[string]string{"environment": "production"})
		if err != nil || resolved["environment"] != "production" {
			t.Fatalf("%s.ResolveVars(production) = %v, %v", pipelineName, resolved, err)
		}
		if _, err := pipeline.ResolveVars(map[string]string{"environment": ""}); err == nil || !strings.Contains(err.Error(), "must not be empty") {
			t.Fatalf("%s.ResolveVars(environment=\"\") err = %v, want must not be empty", pipelineName, err)
		}
	}

	def, _ := loaded.Pipeline("default")
	resolved, err := def.ResolveVars(map[string]string{"notes": ""})
	if err != nil || resolved["environment"] != "staging" || resolved["notes"] != "" {
		t.Fatalf("default.ResolveVars(notes=\"\") = %v, %v", resolved, err)
	}

	explicit, _ := loaded.Pipeline("explicit-override")
	if resolved, err := explicit.ResolveVars(map[string]string{"environment": ""}); err != nil || resolved["environment"] != "" {
		t.Fatalf("explicit-override.ResolveVars(environment=\"\") = %v, %v", resolved, err)
	}

	cleared, _ := loaded.Pipeline("child-cleared")
	if resolved, err := cleared.ResolveVars(map[string]string{"environment": ""}); err != nil || resolved["environment"] != "" {
		t.Fatalf("child-cleared.ResolveVars(environment=\"\") = %v, %v", resolved, err)
	}

	autoDir := writeFiles(t, map[string]string{
		"pipelines/deploy.yaml":  "description: Deploy.\ninputs:\n  environment:\n    description: Env\n  region:\n    description: Region\nsteps:\n  - name: deploy\n    run: true\n",
		"pipelines/default.yaml": "description: Default.\ninputs:\n  environment:\n    default: staging\n  region:\n    default: us-east-1\nsteps:\n  - name: kick\n    trigger: deploy\n",
		"automations/bad.md":     "---\nrepo: owner/repo\npipeline: default\nvars:\n  environment: \"\"\n  region: \"\"\n---\nRun deploy.\n",
	})
	autoLoaded, err := loadAlone(autoDir)
	if err != nil {
		t.Fatalf("Load(autoDir) unexpected error: %v", err)
	}
	if err := autoLoaded.Validate("default", []string{"owner/repo"}); err == nil || !strings.Contains(err.Error(), "vars must not be empty") || !strings.Contains(err.Error(), "environment") || !strings.Contains(err.Error(), "region") {
		t.Fatalf("Validate(autoDir) err = %v, want vars must not be empty for environment and region", err)
	}

	overrideDir := writeFiles(t, map[string]string{
		"pipelines/deploy.yaml": "description: Deploy.\ninputs:\n  environment:\n    description: Env\nsteps:\n  - name: deploy\n    run: true\n",
		"pipelines/base.yaml":   "description: Base.\ninputs:\n  environment:\n    default: \"\"\nsteps:\n  - name: work\n    run: true\n",
		"pipelines/child.yaml":  "extends: base\ninputs:\n  environment:\n    default: staging\nsteps:\n  - name: kick\n    trigger: deploy\n",
	})
	overrideLoaded, err := loadAlone(overrideDir)
	if err != nil {
		t.Fatalf("Load(overrideDir) unexpected error: %v", err)
	}
	basePipeline, _ := overrideLoaded.Pipeline("base")
	if resolved, err := basePipeline.ResolveVars(map[string]string{"environment": ""}); err != nil || resolved["environment"] != "" {
		t.Fatalf("base.ResolveVars(environment=\"\") = %v, %v", resolved, err)
	}
	childPipeline, _ := overrideLoaded.Pipeline("child")
	if _, err := childPipeline.ResolveVars(map[string]string{"environment": ""}); err == nil || !strings.Contains(err.Error(), "must not be empty") {
		t.Fatalf("child.ResolveVars(environment=\"\") err = %v, want must not be empty", err)
	}
}
