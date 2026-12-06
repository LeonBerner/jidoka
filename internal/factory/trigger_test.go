package factory

import (
	"maps"
	"strings"
	"testing"
)

func TestTriggerStepsAndCycleDetection(t *testing.T) {
	t.Run("shorthand, mapping, parent inputs, and extends", func(t *testing.T) {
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

		loaded, err := Load(dir)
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

		overridden := def.WithOverride("codex", "gpt-5")
		if overridden.Steps[1].Harness != "" || overridden.Steps[1].Model != "" || overridden.Steps[1].Trigger == nil {
			t.Fatalf("WithOverride mutated trigger step: %+v", overridden.Steps[1])
		}
		// Ensure clone isolation between pipeline and overridden copy.
		overridden.Steps[3].Trigger.Vars["environment"] = "mutated"
		if def.Steps[3].Trigger.Vars["environment"] != "production" {
			t.Fatalf("WithOverride aliased trigger vars map")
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
	})

	t.Run("validation errors", func(t *testing.T) {
		baseFiles := func(extra map[string]string) map[string]string {
			files := map[string]string{
				"agents/work.md": "---\nharness: claude\n---\nWork.\n",
				"pipelines/target.yaml": `description: Target pipeline.
inputs:
  environment:
    description: Required target environment
  region:
    description: Optional region
    default: us-east-1
steps:
  - name: run
    run: true
`,
			}
			maps.Copy(files, extra)
			return files
		}

		cases := []struct {
			name  string
			files map[string]string
			want  string
		}{
			{
				name: "trigger combined with run",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\nsteps:\n  - name: a\n    run: true\n    trigger: target\n",
				}),
				want: "trigger cannot be combined with agent, run, or gate",
			},
			{
				name: "trigger combined with agent",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\nsteps:\n  - name: a\n    agent: work\n    trigger: target\n",
				}),
				want: "trigger cannot be combined with agent, run, or gate",
			},
			{
				name: "trigger combined with gate",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate: Continue?\n    trigger: target\n  - name: c\n    run: true\n",
				}),
				want: "gate cannot be combined with trigger",
			},
			{
				name: "trigger with step timeout",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\nsteps:\n  - name: a\n    trigger: target\n    timeout: 5m\n",
				}),
				want: "trigger steps cannot set timeout or idle_timeout",
			},
			{
				name: "trigger with harness",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\nsteps:\n  - name: a\n    trigger: target\n    harness: claude\n",
				}),
				want: "trigger steps cannot set harness or model",
			},
			{
				name: "unknown key inside trigger mapping",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\nsteps:\n  - name: a\n    trigger:\n      pipeline: target\n      unknown: yes\n",
				}),
				want: "unknown key trigger.unknown",
			},
			{
				name: "missing target pipeline",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\nsteps:\n  - name: a\n    trigger: does-not-exist\n",
				}),
				want: `trigger references unknown pipeline "does-not-exist"`,
			},
			{
				name: "missing required child input",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\nsteps:\n  - name: a\n    trigger: target\n",
				}),
				want: `requires input "environment"`,
			},
			{
				name: "empty required child input in trigger vars",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\nsteps:\n  - name: a\n    trigger:\n      pipeline: target\n      vars:\n        environment: \"\"\n",
				}),
				want: `requires non-empty input "environment"`,
			},
			{
				name: "unknown child input in trigger vars",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\nsteps:\n  - name: a\n    trigger:\n      pipeline: target\n      vars:\n        environment: prod\n        bogus: val\n",
				}),
				want: `trigger var "bogus" is not an input of pipeline "target"`,
			},
			{
				name: "reserved repo in trigger vars",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\nsteps:\n  - name: a\n    trigger:\n      pipeline: target\n      vars:\n        environment: prod\n        repo: owner/other\n",
				}),
				want: `trigger var "repo" is reserved`,
			},
			{
				name: "oversize trigger var value",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\nsteps:\n  - name: a\n    trigger:\n      pipeline: target\n      vars:\n        environment: \"" + strings.Repeat("x", MaxInputBytes+1) + "\"\n",
				}),
				want: "at most 1024 bytes",
			},
			{
				name: "NUL byte in trigger var value",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\nsteps:\n  - name: a\n    trigger:\n      pipeline: target\n      vars:\n        environment: \"prod\\0bad\"\n",
				}),
				want: "must not contain NUL bytes",
			},
			{
				name: "self cycle",
				files: map[string]string{
					"pipelines/a.yaml": "description: Self cycle.\nsteps:\n  - name: loop\n    trigger: a\n",
				},
				want: "trigger cycle: a -> a",
			},
			{
				name: "two-pipeline cycle",
				files: map[string]string{
					"pipelines/a.yaml": "description: A.\nsteps:\n  - name: go-b\n    trigger: b\n",
					"pipelines/b.yaml": "description: B.\nsteps:\n  - name: go-a\n    trigger: a\n",
				},
				want: "trigger cycle: a -> b -> a",
			},
			{
				name: "cycle through extends",
				files: map[string]string{
					"pipelines/base.yaml":  "description: Base.\nsteps:\n  - name: go-b\n    trigger: b\n",
					"pipelines/child.yaml": "extends: base\n",
					"pipelines/b.yaml":     "description: B.\nsteps:\n  - name: go-child\n    trigger: child\n",
				},
				want: "trigger cycle: b -> child -> b",
			},
			{
				name: "empty parent default inherited by trigger step",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\ninputs:\n  environment:\n    default: \"\"\nsteps:\n  - name: kick\n    trigger: target\n",
				}),
				want: `requires non-empty input "environment"`,
			},
			{
				name: "empty parent default inherited by trigger step via extends input override",
				files: baseFiles(map[string]string{
					"pipelines/base.yaml":  "description: Base.\ninputs:\n  environment:\n    default: staging\nsteps:\n  - name: kick\n    trigger: target\n",
					"pipelines/child.yaml": "extends: base\ninputs:\n  environment:\n    default: \"\"\n",
				}),
				want: `requires non-empty input "environment"`,
			},
			{
				name: "empty parent default inherited by trigger step added via extends",
				files: baseFiles(map[string]string{
					"pipelines/base.yaml":  "description: Base.\ninputs:\n  environment:\n    default: \"\"\nsteps:\n  - name: work\n    run: true\n",
					"pipelines/child.yaml": "extends: base\nsteps:\n  - name: kick\n    trigger: target\n",
				}),
				want: `requires non-empty input "environment"`,
			},
			{
				name: "empty parent default inherited after extends clears trigger vars",
				files: baseFiles(map[string]string{
					"pipelines/base.yaml":  "description: Base.\ninputs:\n  environment:\n    default: \"\"\nsteps:\n  - name: kick\n    trigger:\n      pipeline: target\n      vars:\n        environment: prod\n",
					"pipelines/child.yaml": "extends: base\nsteps:\n  - name: kick\n    trigger:\n      vars: null\n",
				}),
				want: `requires non-empty input "environment"`,
			},
			{
				name: "chained trigger graph with empty parent default",
				files: baseFiles(map[string]string{
					"pipelines/middle.yaml": "description: Middle.\ninputs:\n  environment:\n    default: staging\nsteps:\n  - name: to-target\n    trigger: target\n",
					"pipelines/entry.yaml":  "description: Entry.\ninputs:\n  environment:\n    default: \"\"\nsteps:\n  - name: to-middle\n    trigger: middle\n",
				}),
				want: `requires non-empty input "environment"`,
			},
			{
				name: "chained trigger graph with explicit empty vars override",
				files: baseFiles(map[string]string{
					"pipelines/middle.yaml": "description: Middle.\ninputs:\n  environment:\n    default: staging\nsteps:\n  - name: to-target\n    trigger: target\n",
					"pipelines/entry.yaml":  "description: Entry.\nsteps:\n  - name: to-middle\n    trigger:\n      pipeline: middle\n      vars:\n        environment: \"\"\n",
				}),
				want: `requires non-empty input "environment"`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := Load(writeFiles(t, tc.files))
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("Load() err = %v, want substring %q", err, tc.want)
				}
			})
		}
	})
}

func TestOnMergeParsingInheritanceValidationAndCycles(t *testing.T) {
	t.Run("single mapping, list, parent inputs, extends inheritance and replacement", func(t *testing.T) {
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

		loaded, err := Load(dir)
		if err != nil {
			t.Fatalf("Load() unexpected error: %v", err)
		}

		single := loaded.Pipelines["single"]
		if len(single.OnMerge) != 1 || single.OnMerge[0].Pipeline != "deploy" || len(single.OnMerge[0].Vars) != 0 {
			t.Fatalf("single.OnMerge = %+v", single.OnMerge)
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
		if multi.OnMerge[2].Pipeline != "notify" || len(multi.OnMerge[2].Vars) != 0 {
			t.Fatalf("multi.OnMerge[2] = %+v", multi.OnMerge[2])
		}

		// WithOverride clones OnMerge so mutations cannot alias.
		overridden := multi.WithOverride("claude", "sonnet")
		overridden.OnMerge[0].Vars["environment"] = "mutated"
		if multi.OnMerge[0].Vars["environment"] != "staging" {
			t.Fatalf("WithOverride aliased OnMerge vars map")
		}

		// extends inherits parent's on_merge when omitted.
		inherited := loaded.Pipelines["child-inherit"]
		if len(inherited.OnMerge) != 1 || inherited.OnMerge[0].Pipeline != "deploy" {
			t.Fatalf("child-inherit.OnMerge = %+v", inherited.OnMerge)
		}

		// extends replaces parent's on_merge when set.
		replaced := loaded.Pipelines["child-replace"]
		if len(replaced.OnMerge) != 1 || replaced.OnMerge[0].Pipeline != "notify" {
			t.Fatalf("child-replace.OnMerge = %+v", replaced.OnMerge)
		}

		// extends clears parent's on_merge with [] or null.
		if got := loaded.Pipelines["child-clear-list"].OnMerge; len(got) != 0 {
			t.Fatalf("child-clear-list.OnMerge = %+v, want empty", got)
		}
		if got := loaded.Pipelines["child-clear-null"].OnMerge; len(got) != 0 {
			t.Fatalf("child-clear-null.OnMerge = %+v, want empty", got)
		}
	})

	t.Run("validation errors and combined cycles", func(t *testing.T) {
		baseFiles := func(extra map[string]string) map[string]string {
			files := map[string]string{
				"pipelines/target.yaml": `description: Target pipeline.
inputs:
  environment:
    description: Required env
  region:
    description: Optional region
    default: us-east-1
steps:
  - name: run
    run: true
`,
			}
			maps.Copy(files, extra)
			return files
		}

		cases := []struct {
			name  string
			files map[string]string
			want  string
		}{
			{
				name: "scalar on_merge rejected",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\non_merge: target\nsteps:\n  - name: a\n    run: true\n",
				}),
				want: "on_merge must be a mapping or list of mappings",
			},
			{
				name: "non-mapping list entry rejected",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\non_merge:\n  - target\nsteps:\n  - name: a\n    run: true\n",
				}),
				want: "on_merge entry must be a mapping",
			},
			{
				name: "missing pipeline in on_merge mapping",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\non_merge:\n  vars:\n    environment: prod\nsteps:\n  - name: a\n    run: true\n",
				}),
				want: "on_merge pipeline is required",
			},
			{
				name: "unknown key inside on_merge mapping",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\non_merge:\n  pipeline: target\n  extra: nope\nsteps:\n  - name: a\n    run: true\n",
				}),
				want: "unknown key on_merge.extra",
			},
			{
				name: "missing target pipeline",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\non_merge:\n  pipeline: does-not-exist\nsteps:\n  - name: a\n    run: true\n",
				}),
				want: `on_merge references unknown pipeline "does-not-exist"`,
			},
			{
				name: "missing required input",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\non_merge:\n  pipeline: target\nsteps:\n  - name: a\n    run: true\n",
				}),
				want: `requires input "environment"`,
			},
			{
				name: "empty required input in on_merge vars",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\non_merge:\n  pipeline: target\n  vars:\n    environment: \"\"\nsteps:\n  - name: a\n    run: true\n",
				}),
				want: `requires non-empty input "environment"`,
			},
			{
				name: "unknown input in on_merge vars",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\non_merge:\n  pipeline: target\n  vars:\n    environment: prod\n    bogus: val\nsteps:\n  - name: a\n    run: true\n",
				}),
				want: `on_merge var "bogus" is not an input of pipeline "target"`,
			},
			{
				name: "reserved repo in on_merge vars",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\non_merge:\n  pipeline: target\n  vars:\n    environment: prod\n    repo: owner/other\nsteps:\n  - name: a\n    run: true\n",
				}),
				want: `on_merge var "repo" is reserved`,
			},
			{
				name: "on_merge self cycle",
				files: map[string]string{
					"pipelines/a.yaml": "description: Self cycle.\non_merge:\n  pipeline: a\nsteps:\n  - name: work\n    run: true\n",
				},
				want: "trigger cycle: a -> a",
			},
			{
				name: "on_merge two-pipeline cycle",
				files: map[string]string{
					"pipelines/a.yaml": "description: A.\non_merge:\n  pipeline: b\nsteps:\n  - name: work\n    run: true\n",
					"pipelines/b.yaml": "description: B.\non_merge:\n  pipeline: a\nsteps:\n  - name: work\n    run: true\n",
				},
				want: "trigger cycle: a -> b -> a",
			},
			{
				name: "combined trigger step and on_merge cycle",
				files: map[string]string{
					"pipelines/a.yaml": "description: A.\nsteps:\n  - name: go-b\n    trigger: b\n",
					"pipelines/b.yaml": "description: B.\non_merge:\n  pipeline: a\nsteps:\n  - name: work\n    run: true\n",
				},
				want: "trigger cycle: a -> b -> a",
			},
			{
				name: "combined on_merge and trigger step cycle via extends",
				files: map[string]string{
					"pipelines/base.yaml":  "description: Base.\non_merge:\n  pipeline: b\nsteps:\n  - name: work\n    run: true\n",
					"pipelines/child.yaml": "extends: base\n",
					"pipelines/b.yaml":     "description: B.\nsteps:\n  - name: go-child\n    trigger: child\n",
				},
				want: "trigger cycle: b -> child -> b",
			},
			{
				name: "empty parent default inherited by single on_merge",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\ninputs:\n  environment:\n    default: \"\"\non_merge:\n  pipeline: target\nsteps:\n  - name: work\n    run: true\n",
				}),
				want: `requires non-empty input "environment"`,
			},
			{
				name: "empty parent default inherited by list on_merge entry",
				files: baseFiles(map[string]string{
					"pipelines/default.yaml": "description: Bad.\ninputs:\n  environment:\n    default: \"\"\non_merge:\n  - pipeline: target\n    vars:\n      environment: staging\n  - pipeline: target\nsteps:\n  - name: work\n    run: true\n",
				}),
				want: `on_merge[1] pipeline "target" requires non-empty input "environment"`,
			},
			{
				name: "empty parent default inherited by on_merge via extends",
				files: baseFiles(map[string]string{
					"pipelines/base.yaml":  "description: Base.\ninputs:\n  environment:\n    default: staging\non_merge:\n  pipeline: target\nsteps:\n  - name: work\n    run: true\n",
					"pipelines/child.yaml": "extends: base\ninputs:\n  environment:\n    default: \"\"\n",
				}),
				want: `requires non-empty input "environment"`,
			},
			{
				name: "chained trigger to on_merge graph with empty parent default",
				files: baseFiles(map[string]string{
					"pipelines/middle.yaml": "description: Middle.\ninputs:\n  environment:\n    default: staging\non_merge:\n  pipeline: target\nsteps:\n  - name: work\n    run: true\n",
					"pipelines/entry.yaml":  "description: Entry.\ninputs:\n  environment:\n    default: \"\"\nsteps:\n  - name: kick\n    trigger: middle\n",
				}),
				want: `requires non-empty input "environment"`,
			},
			{
				name: "chained on_merge to trigger graph with empty parent default",
				files: baseFiles(map[string]string{
					"pipelines/middle.yaml": "description: Middle.\ninputs:\n  environment:\n    default: staging\nsteps:\n  - name: kick\n    trigger: target\n",
					"pipelines/entry.yaml":  "description: Entry.\ninputs:\n  environment:\n    default: \"\"\non_merge:\n  pipeline: middle\nsteps:\n  - name: work\n    run: true\n",
				}),
				want: `requires non-empty input "environment"`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, err := Load(writeFiles(t, tc.files))
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("Load() err = %v, want substring %q", err, tc.want)
				}
			})
		}
	})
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

	loaded, err := Load(dir)
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	// default has no directly required inputs, so it remains a valid default_pipeline.
	if err := loaded.Validate("default", []string{"owner/repo"}); err != nil {
		t.Fatalf("Validate(default) unexpected error: %v", err)
	}

	// Default resolution (omitting environment) succeeds with the non-empty default.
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
		// Non-empty explicit override succeeds.
		resolved, err = pipeline.ResolveVars(map[string]string{"environment": "production"})
		if err != nil || resolved["environment"] != "production" {
			t.Fatalf("%s.ResolveVars(production) = %v, %v", pipelineName, resolved, err)
		}
		// Explicit empty string for inherited required input is rejected.
		if _, err := pipeline.ResolveVars(map[string]string{"environment": ""}); err == nil || !strings.Contains(err.Error(), "must not be empty") {
			t.Fatalf("%s.ResolveVars(environment=\"\") err = %v, want must not be empty", pipelineName, err)
		}
	}

	// Optional input with default: "" that is NOT required downstream still accepts "".
	def, _ := loaded.Pipeline("default")
	resolved, err := def.ResolveVars(map[string]string{"notes": ""})
	if err != nil || resolved["environment"] != "staging" || resolved["notes"] != "" {
		t.Fatalf("default.ResolveVars(notes=\"\") = %v, %v", resolved, err)
	}

	// Explicit trigger vars override decouples parent input from downstream requirement.
	explicit, _ := loaded.Pipeline("explicit-override")
	if resolved, err := explicit.ResolveVars(map[string]string{"environment": ""}); err != nil || resolved["environment"] != "" {
		t.Fatalf("explicit-override.ResolveVars(environment=\"\") = %v, %v", resolved, err)
	}

	// Clearing on_merge via extends removes the inherited non-empty requirement.
	cleared, _ := loaded.Pipeline("child-cleared")
	if resolved, err := cleared.ResolveVars(map[string]string{"environment": ""}); err != nil || resolved["environment"] != "" {
		t.Fatalf("child-cleared.ResolveVars(environment=\"\") = %v, %v", resolved, err)
	}

	// File automation setting empty string for an inherited required input is rejected by Validate.
	autoDir := writeFiles(t, map[string]string{
		"pipelines/deploy.yaml":  "description: Deploy.\ninputs:\n  environment:\n    description: Env\n  region:\n    description: Region\nsteps:\n  - name: deploy\n    run: true\n",
		"pipelines/default.yaml": "description: Default.\ninputs:\n  environment:\n    default: staging\n  region:\n    default: us-east-1\nsteps:\n  - name: kick\n    trigger: deploy\n",
		"automations/bad.md":     "---\nrepo: owner/repo\npipeline: default\nvars:\n  environment: \"\"\n  region: \"\"\n---\nRun deploy.\n",
	})
	autoLoaded, err := Load(autoDir)
	if err != nil {
		t.Fatalf("Load(autoDir) unexpected error: %v", err)
	}
	if err := autoLoaded.Validate("default", []string{"owner/repo"}); err == nil || !strings.Contains(err.Error(), "vars must not be empty") || !strings.Contains(err.Error(), "environment") || !strings.Contains(err.Error(), "region") {
		t.Fatalf("Validate(autoDir) err = %v, want vars must not be empty for environment and region", err)
	}

	// Child pipeline overriding an empty base default to non-empty while adding a trigger is valid,
	// and the base pipeline without triggers continues to allow empty values.
	overrideDir := writeFiles(t, map[string]string{
		"pipelines/deploy.yaml": "description: Deploy.\ninputs:\n  environment:\n    description: Env\nsteps:\n  - name: deploy\n    run: true\n",
		"pipelines/base.yaml":   "description: Base.\ninputs:\n  environment:\n    default: \"\"\nsteps:\n  - name: work\n    run: true\n",
		"pipelines/child.yaml":  "extends: base\ninputs:\n  environment:\n    default: staging\nsteps:\n  - name: kick\n    trigger: deploy\n",
	})
	overrideLoaded, err := Load(overrideDir)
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
