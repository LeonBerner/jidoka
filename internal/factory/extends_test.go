package factory

import (
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

func TestPipelineExtendsAndOverrides(t *testing.T) {
	files := map[string]string{
		"agents/implement.md": "---\nharness: claude\n---\nImplement.\n",
		"agents/review.md":    "---\nharness: claude\nmodel: sonnet\n---\nReview.\n",
		"agents/publish.md":   "---\nharness: claude\n---\nPublish.\n",
		"scripts/review.sh":   "#!/bin/sh\ntsune agent review\n",
		"scripts/publish.sh":  "#!/bin/sh\ntsune agent publish\n",
		"pipelines/default.yaml": `description: Default pipeline.
timeout: 60m
queue_timeout: 4h
steps:
  - name: checkout
    timeout: 5m
    run: checkout.sh
  - name: implement
    agent: implement
  - name: review
    timeout: 15m
    run: review.sh
  - name: publish
    timeout: 10m
    run: publish.sh
`,
		// Alphabetically before "default" to verify load-order independence.
		"pipelines/aaa-neon.yaml": `description: Default pipeline on Antigravity (Gemini 4 Neon).
extends: default
harness: agy
model: gemini-4-neon-high
`,
		"pipelines/cross-model.yaml": `extends: aaa-neon
queue_timeout: 30m
steps:
  - name: review
    harness: claude
    model: opus
  - name: publish
    harness: codex
  - name: verify
    run: go test ./...
`,
		"pipelines/base-pinned.yaml": `description: Base pinned.
harness: claude
model: sonnet
steps:
  - name: implement
    agent: implement
  - name: review
    run: review.sh
    harness: codex
    model: gpt-5
`,
		"pipelines/child-pinned.yaml": `description: Child overrides unpinned steps.
extends: base-pinned
harness: agy
model: gemini-4-neon-high
`,
	}

	loaded, err := loadAlone(writeFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}

	neon, ok := loaded.Pipeline("aaa-neon")
	if !ok {
		t.Fatal("missing aaa-neon pipeline")
	}
	if neon.Extends != "default" || neon.Description != "Default pipeline on Antigravity (Gemini 4 Neon)." || neon.Timeout != 60*time.Minute || neon.QueueTimeout != 4*time.Hour || neon.Harness != "agy" || neon.Model != "gemini-4-neon-high" {
		t.Fatalf("neon = %+v", neon)
	}
	if len(neon.Steps) != 4 {
		t.Fatalf("neon steps = %+v", neon.Steps)
	}
	for _, step := range neon.Steps {
		if step.Harness != "agy" || step.Model != "gemini-4-neon-high" {
			t.Fatalf("neon step %s = %+v", step.Name, step)
		}
	}
	if neon.Steps[0].TimeoutMillis != (5*time.Minute).Milliseconds() || neon.Steps[1].Run != "tsune agent implement" || neon.Steps[2].TimeoutMillis != (15*time.Minute).Milliseconds() {
		t.Fatalf("neon steps = %+v", neon.Steps)
	}

	cross, ok := loaded.Pipeline("cross-model")
	if !ok {
		t.Fatal("missing cross-model pipeline")
	}
	if cross.Extends != "aaa-neon" || cross.Description != neon.Description || cross.Timeout != 60*time.Minute || cross.QueueTimeout != 30*time.Minute || len(cross.Steps) != 5 {
		t.Fatalf("cross = %+v", cross)
	}
	if s := cross.Steps[1]; s.Name != "implement" || s.Harness != "agy" || s.Model != "gemini-4-neon-high" {
		t.Fatalf("implement step = %+v", s)
	}
	if s := cross.Steps[2]; s.Name != "review" || s.Run != "review.sh" || s.TimeoutMillis != (15*time.Minute).Milliseconds() || s.Harness != "claude" || s.Model != "opus" {
		t.Fatalf("review step = %+v", s)
	}
	if s := cross.Steps[3]; s.Name != "publish" || s.Run != "publish.sh" || s.Harness != "codex" || s.Model != "" {
		t.Fatalf("publish step = %+v", s)
	}
	if s := cross.Steps[4]; s.Name != "verify" || s.Run != "go test ./..." || s.Harness != "agy" || s.Model != "gemini-4-neon-high" {
		t.Fatalf("verify step = %+v", s)
	}

	childPinned, ok := loaded.Pipeline("child-pinned")
	if !ok {
		t.Fatal("missing child-pinned pipeline")
	}
	if s := childPinned.Steps[0]; s.Name != "implement" || s.Harness != "agy" || s.Model != "gemini-4-neon-high" {
		t.Fatalf("child-pinned implement = %+v", s)
	}
	if s := childPinned.Steps[1]; s.Name != "review" || s.Harness != "codex" || s.Model != "gpt-5" {
		t.Fatalf("child-pinned review should keep base explicit step override: %+v", s)
	}
}

func TestPipelineExtendsHarnessSwitchClearsInheritedModelOnlyStepOverride(t *testing.T) {
	files := map[string]string{
		"agents/implement.md": "---\nharness: claude\n---\nImplement.\n",
		"scripts/review.sh":   "#!/bin/sh\ntsune agent review\n",
		"scripts/publish.sh":  "#!/bin/sh\ntsune agent publish\n",
		"pipelines/base.yaml": `description: Base with pipeline harness and model-only step override.
harness: claude
model: sonnet
steps:
  - name: implement
    agent: implement
  - name: review
    run: review.sh
    model: opus
  - name: publish
    run: publish.sh
    harness: codex
    model: gpt-5
`,
		"pipelines/switch-with-model.yaml": `description: Switch harness with pipeline model.
extends: base
harness: agy
model: gemini-4-neon-high
`,
		"pipelines/switch-default-model.yaml": `description: Switch harness without pipeline model.
extends: base
harness: agy
`,
		"pipelines/switch-step-override.yaml": `description: Switch harness and set new step model.
extends: base
harness: agy
model: gemini-4-neon-high
steps:
  - name: review
    model: gemini-4-neon-low
`,
		"pipelines/same-harness.yaml": `description: Change pipeline model without switching harness.
extends: base
model: haiku
`,
		"pipelines/no-harness-base.yaml": `description: Base without pipeline harness but with model-only step override.
steps:
  - name: review
    run: review.sh
    model: opus
`,
		"pipelines/no-harness-child.yaml": `description: Child sets harness over base without pipeline harness.
extends: no-harness-base
harness: agy
model: gemini-4-neon-high
`,
	}

	loaded, err := loadAlone(writeFiles(t, files))
	if err != nil {
		t.Fatal(err)
	}

	switchWithModel := loaded.Pipelines["switch-with-model"]
	if s := switchWithModel.Steps[0]; s.Name != "implement" || s.Harness != "agy" || s.Model != "gemini-4-neon-high" {
		t.Fatalf("switch-with-model implement = %+v", s)
	}
	if s := switchWithModel.Steps[1]; s.Name != "review" || s.Harness != "agy" || s.Model != "gemini-4-neon-high" {
		t.Fatalf("switch-with-model review should drop inherited model-only override: %+v", s)
	}
	if s := switchWithModel.Steps[2]; s.Name != "publish" || s.Harness != "codex" || s.Model != "gpt-5" {
		t.Fatalf("switch-with-model publish should keep explicit harness+model override: %+v", s)
	}

	switchDefault := loaded.Pipelines["switch-default-model"]
	if s := switchDefault.Steps[1]; s.Name != "review" || s.Harness != "agy" || s.Model != "" {
		t.Fatalf("switch-default-model review should clear inherited model: %+v", s)
	}

	switchStepOverride := loaded.Pipelines["switch-step-override"]
	if s := switchStepOverride.Steps[1]; s.Name != "review" || s.Harness != "agy" || s.Model != "gemini-4-neon-low" {
		t.Fatalf("switch-step-override review should apply child step model: %+v", s)
	}

	sameHarness := loaded.Pipelines["same-harness"]
	if s := sameHarness.Steps[0]; s.Name != "implement" || s.Harness != "claude" || s.Model != "haiku" {
		t.Fatalf("same-harness implement = %+v", s)
	}
	if s := sameHarness.Steps[1]; s.Name != "review" || s.Harness != "claude" || s.Model != "opus" {
		t.Fatalf("same-harness review should keep model-only step override: %+v", s)
	}

	noHarnessChild := loaded.Pipelines["no-harness-child"]
	if s := noHarnessChild.Steps[0]; s.Name != "review" || s.Harness != "agy" || s.Model != "gemini-4-neon-high" {
		t.Fatalf("no-harness-child review should drop inherited model-only override: %+v", s)
	}
}

func TestPipelineWithOverridePreservesClearedStepModel(t *testing.T) {
	pipeline := Pipeline{
		Name:         "mixed",
		AgentOptions: contract.AgentOptions{Harness: "codex", Model: "gpt-5-codex"},
		Steps: []runnerv1.Step{
			{Name: "implement", Run: "tsune agent implement"},
			{Name: "review", Run: "tsune agent review", AgentOptions: runnerv1.AgentOptions{Harness: "claude", Model: "opus"}},
		},
	}
	overridden := pipeline.WithAgentOptions(contract.AgentOptions{Harness: "codex"})
	if got := overridden.EffectiveStep(overridden.Steps[0]); got.Harness != "codex" || got.Model != "gpt-5-codex" {
		t.Fatalf("implement step = %+v, want codex/gpt-5-codex", got)
	}
	if got := overridden.EffectiveStep(overridden.Steps[1]); got.Harness != "codex" || got.Model != "" {
		t.Fatalf("review step = %+v, want codex with cleared model", got)
	}
}

func TestEffortAndAdvisorFollowTheOverrideLayers(t *testing.T) {
	loaded, err := FromSources(map[string]string{
		"agents/implement.md":  "---\nharness: claude\nmodel: sonnet\neffort: medium\n---\nImplement.\n",
		"pipelines/base.yaml":  "description: Base.\neffort: high\nadvisor: opus\nsteps:\n  - name: plan\n    agent: implement\n  - name: build\n    agent: implement\n    effort: low\n",
		"pipelines/child.yaml": "extends: base\neffort: max\nsteps:\n  - name: build\n    advisor: fable\n",
		"pipelines/codex.yaml": "extends: base\nharness: codex\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		pipeline    string
		job         contract.AgentOptions
		plan, build contract.AgentOptions
	}{
		{"base", contract.AgentOptions{}, contract.AgentOptions{Harness: "claude", Model: "sonnet", Effort: "high", Advisor: "opus"}, contract.AgentOptions{Harness: "claude", Model: "sonnet", Effort: "low", Advisor: "opus"}},
		{"child", contract.AgentOptions{}, contract.AgentOptions{Harness: "claude", Model: "sonnet", Effort: "max", Advisor: "opus"}, contract.AgentOptions{Harness: "claude", Model: "sonnet", Effort: "low", Advisor: "fable"}},
		{"codex", contract.AgentOptions{}, contract.AgentOptions{Harness: "codex"}, contract.AgentOptions{Harness: "codex"}},
		{"base", contract.AgentOptions{Effort: "xhigh"}, contract.AgentOptions{Harness: "claude", Model: "sonnet", Effort: "xhigh", Advisor: "opus"}, contract.AgentOptions{Harness: "claude", Model: "sonnet", Effort: "xhigh", Advisor: "opus"}},
		{"base", contract.AgentOptions{Harness: "codex"}, contract.AgentOptions{Harness: "codex"}, contract.AgentOptions{Harness: "codex"}},
	} {
		pipeline, _ := loaded.Pipeline(test.pipeline)
		pipeline = pipeline.WithAgentOptions(test.job)
		for i, want := range []contract.AgentOptions{test.plan, test.build} {
			agents := loaded.StepAgents(pipeline.EffectiveStep(pipeline.Steps[i]))
			if len(agents) != 1 {
				t.Fatalf("%s step %d runs %+v", test.pipeline, i, agents)
			}
			if got := (contract.AgentOptions{Harness: agents[0].Harness, Model: agents[0].Model, Effort: agents[0].Effort, Advisor: agents[0].Advisor}); got != want {
				t.Errorf("%s with %+v, step %d = %+v, want %+v", test.pipeline, test.job, i, got, want)
			}
		}
	}
}

func TestPipelineRunsOnInheritanceAndOverride(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"pipelines/base.yaml": `description: Base iOS build.
runs_on: [" MacOS ", arm64, macos]
steps:
  - name: build
    run: echo build
`,
		"pipelines/inherited.yaml": `description: Inherits runs_on from base.
extends: base
`,
		"pipelines/overridden.yaml": `description: Overrides runs_on.
extends: base
runs_on: [GPU, linux]
`,
		"pipelines/cleared.yaml": `description: Clears inherited runs_on to match any runner.
extends: base
runs_on: []
`,
		"automations/nightly.md": `---
repo: owner/repo
pipeline: base
runs_on: [VPC, "  GPU "]
---
Run nightly checks.
`,
	})

	loaded, err := loadAlone(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(loaded.Pipelines["base"].RunsOn, ","); got != "arm64,macos" {
		t.Fatalf("base runs_on = %q, want arm64,macos", got)
	}
	if got := strings.Join(loaded.Pipelines["inherited"].RunsOn, ","); got != "arm64,macos" {
		t.Fatalf("inherited runs_on = %q, want arm64,macos", got)
	}
	if got := strings.Join(loaded.Pipelines["overridden"].RunsOn, ","); got != "gpu,linux" {
		t.Fatalf("overridden runs_on = %q, want gpu,linux", got)
	}
	if got := loaded.Pipelines["cleared"].RunsOn; len(got) != 0 {
		t.Fatalf("cleared runs_on = %v, want empty", got)
	}
	if len(loaded.Automations) != 1 || strings.Join(loaded.Automations[0].RunsOn, ",") != "gpu,vpc" {
		t.Fatalf("automations = %+v", loaded.Automations)
	}
}

func TestPipelineIsolationInheritanceAndOverride(t *testing.T) {
	loaded, err := loadAlone(writeFiles(t, map[string]string{
		"pipelines/base.yaml": `description: Untrusted input.
isolation: gvisor
steps:
  - name: build
    run: echo build
`,
		"pipelines/inherited.yaml": "extends: base\n",
		"pipelines/stronger.yaml":  "extends: base\nisolation: microvm\n",
		"pipelines/cleared.yaml":   "extends: base\nisolation: none\n",
		"pipelines/open.yaml":      "description: Trusted input.\nsteps:\n  - name: build\n    run: echo build\n",
	}))
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]runnerv1.Isolation{
		"base":      runnerv1.IsolationGVisor,
		"inherited": runnerv1.IsolationGVisor,
		"stronger":  runnerv1.IsolationMicroVM,
		"cleared":   runnerv1.IsolationNone,
		"open":      runnerv1.IsolationNone,
	} {
		if got := loaded.Pipelines[name].Isolation; got != want {
			t.Errorf("%s isolation = %v, want %v", name, got, want)
		}
	}
}

func TestAChildPipelineChangesTheCommandOfAnInheritedStep(t *testing.T) {
	loaded, err := FromSources(map[string]string{
		"pipelines/base.yaml": `description: Base.
steps:
  - name: checkout
    run: checkout.sh
  - name: check
    timeout: 5m
    idle_timeout: 1m
    harness: codex
    model: gpt-5-codex
    run: check.sh
  - name: publish
    run: publish.sh
`,
		"pipelines/child.yaml": `extends: base
steps:
  - name: check
    run: go test ./...
`,
		"pipelines/slow.yaml": `extends: base
steps:
  - name: check
    timeout: 30m
    idle_timeout: 10m
    run: go test -race ./...
`,
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]runnerv1.Step{
		"child": {Name: "check", Run: "go test ./...", AgentOptions: runnerv1.AgentOptions{Harness: "codex", Model: "gpt-5-codex"}, TimeoutMillis: (5 * time.Minute).Milliseconds(), IdleTimeoutMillis: time.Minute.Milliseconds()},
		"slow":  {Name: "check", Run: "go test -race ./...", AgentOptions: runnerv1.AgentOptions{Harness: "codex", Model: "gpt-5-codex"}, TimeoutMillis: (30 * time.Minute).Milliseconds(), IdleTimeoutMillis: (10 * time.Minute).Milliseconds()},
	} {
		pipeline := loaded.Pipelines[name]
		if got := stepNames(pipeline); got != "checkout check publish" {
			t.Fatalf("%s steps = %s, want the steps of base in the same order", name, got)
		}
		got := pipeline.Steps[1]
		if got.Run != want.Run || got.TimeoutMillis != want.TimeoutMillis || got.IdleTimeoutMillis != want.IdleTimeoutMillis || got.AgentOptions != want.AgentOptions {
			t.Errorf("%s check = %+v, want %+v", name, got, want)
		}
	}
}
