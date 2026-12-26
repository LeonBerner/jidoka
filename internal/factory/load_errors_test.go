package factory

import (
	"maps"
	"strings"
	"testing"
)

type badFactory struct {
	name  string
	files map[string]string
	want  []string
}

const workAgent = "---\nharness: claude\n---\nWork.\n"

const targetPipeline = `description: Target pipeline.
inputs:
  environment:
    description: Required target environment
  region:
    description: Optional region
    default: us-east-1
steps:
  - name: run
    run: true
`

func aPipeline(yaml string) map[string]string {
	return map[string]string{"agents/work.md": workAgent, "pipelines/default.yaml": yaml}
}

func withTarget(yaml string) map[string]string {
	return withTargetFiles(map[string]string{"pipelines/default.yaml": yaml})
}

func withTargetFiles(extra map[string]string) map[string]string {
	files := map[string]string{"agents/work.md": workAgent, "pipelines/target.yaml": targetPipeline}
	maps.Copy(files, extra)
	return files
}

func withRetry(block string) map[string]string {
	files := validFactory()
	files["pipelines/default.yaml"] = defaultPipeline + "retry:\n  " + block + "\n"
	return files
}

func withPushGuard(block string) map[string]string {
	files := validFactory()
	files["pipelines/default.yaml"] = defaultPipeline + "push_guard:\n  " + block + "\n"
	return files
}

func TestABrokenFactoryFailsTheLoad(t *testing.T) {
	for _, test := range []badFactory{
		{
			name:  "inputs: reserved repo",
			files: aPipeline("description: Bad.\ninputs:\n  repo:\n    description: Reserved\nsteps:\n  - name: work\n    run: true\n"),
			want:  []string{`input "repo" is reserved`},
		},
		{
			name:  "inputs: uppercase name",
			files: aPipeline("description: Bad.\ninputs:\n  Target:\n    description: Bad\nsteps:\n  - name: work\n    run: true\n"),
			want:  []string{"invalid name"},
		},
		{
			name:  "inputs: hyphenated name",
			files: aPipeline("description: Bad.\ninputs:\n  target-env:\n    description: Bad\nsteps:\n  - name: work\n    run: true\n"),
			want:  []string{"invalid name"},
		},
		{
			name:  "inputs: digit-leading name",
			files: aPipeline("description: Bad.\ninputs:\n  1env:\n    description: Bad\nsteps:\n  - name: work\n    run: true\n"),
			want:  []string{"invalid name"},
		},
		{
			name:  "inputs: NUL in default value",
			files: aPipeline("description: Bad.\ninputs:\n  env:\n    default: \"bad\\0val\"\nsteps:\n  - name: work\n    run: true\n"),
			want:  []string{"NUL"},
		},
		{
			name:  "inputs: oversize default value",
			files: aPipeline("description: Bad.\ninputs:\n  env:\n    default: \"" + strings.Repeat("a", MaxInputBytes+1) + "\"\nsteps:\n  - name: work\n    run: true\n"),
			want:  []string{"at most 1024 bytes"},
		},
		{
			name:  "gate: combined with run",
			files: aPipeline("description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    run: true\n    gate: Go?\n  - name: c\n    run: true\n"),
			want:  []string{"gate cannot be combined with agent or run"},
		},
		{
			name:  "gate: combined with agent",
			files: aPipeline("description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    agent: work\n    gate: Go?\n  - name: c\n    run: true\n"),
			want:  []string{"gate cannot be combined with agent or run"},
		},
		{
			name:  "gate: empty message scalar",
			files: aPipeline("description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate: \"   \"\n  - name: c\n    run: true\n"),
			want:  []string{"gate message is required"},
		},
		{
			name:  "gate: missing message in mapping",
			files: aPipeline("description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate:\n      timeout: 1h\n  - name: c\n    run: true\n"),
			want:  []string{"gate message is required"},
		},
		{
			name:  "gate: oversize message",
			files: aPipeline("description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate: \"" + strings.Repeat("a", MaxGateMessageBytes+1) + "\"\n  - name: c\n    run: true\n"),
			want:  []string{"at most 1024 bytes"},
		},
		{
			name:  "gate: unknown key inside the mapping",
			files: aPipeline("description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate:\n      message: Go?\n      messge: typo\n  - name: c\n    run: true\n"),
			want:  []string{"unknown key gate.messge"},
		},
		{
			name:  "gate: invalid timeout",
			files: aPipeline("description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate:\n      message: Go?\n      timeout: -5m\n  - name: c\n    run: true\n"),
			want:  []string{"must be a duration of 1s or more"},
		},
		{
			name:  "gate: step-level timeout",
			files: aPipeline("description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate: Go?\n    timeout: 24h\n  - name: c\n    run: true\n"),
			want:  []string{"put timeout inside gate:"},
		},
		{
			name:  "gate: details path traversal",
			files: aPipeline("description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate:\n      message: Go?\n      details: ../foo\n  - name: c\n    run: true\n"),
			want:  []string{"invalid gate details filename"},
		},
		{
			name:  "gate: details with slash",
			files: aPipeline("description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate:\n      message: Go?\n      details: sub/spec.md\n  - name: c\n    run: true\n"),
			want:  []string{"invalid gate details filename"},
		},
		{
			name:  "gate: details leading dot",
			files: aPipeline("description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate:\n      message: Go?\n      details: .hidden\n  - name: c\n    run: true\n"),
			want:  []string{"invalid gate details filename"},
		},
		{
			name:  "gate: first step",
			files: aPipeline("description: Bad.\nsteps:\n  - name: approve\n    gate: Go?\n  - name: finish\n    run: true\n"),
			want:  []string{"gate cannot be the first step"},
		},
		{
			name:  "gate: last step",
			files: aPipeline("description: Bad.\nsteps:\n  - name: checkout\n    run: true\n  - name: approve\n    gate: Go?\n"),
			want:  []string{"gate cannot be the last step"},
		},
		{
			name:  "gate: before checkout",
			files: aPipeline("description: Bad.\nsteps:\n  - name: prep\n    run: true\n  - name: approve\n    gate: Go?\n  - name: checkout\n    run: true\n  - name: finish\n    run: true\n"),
			want:  []string{"gate must appear after checkout"},
		},
		{
			name:  "trigger: combined with run",
			files: withTarget("description: Bad.\nsteps:\n  - name: a\n    run: true\n    trigger: target\n"),
			want:  []string{"trigger cannot be combined with agent, run, or gate"},
		},
		{
			name:  "trigger: combined with agent",
			files: withTarget("description: Bad.\nsteps:\n  - name: a\n    agent: work\n    trigger: target\n"),
			want:  []string{"trigger cannot be combined with agent, run, or gate"},
		},
		{
			name:  "trigger: combined with gate",
			files: withTarget("description: Bad.\nsteps:\n  - name: a\n    run: true\n  - name: b\n    gate: Continue?\n    trigger: target\n  - name: c\n    run: true\n"),
			want:  []string{"gate cannot be combined with trigger"},
		},
		{
			name:  "trigger: with step timeout",
			files: withTarget("description: Bad.\nsteps:\n  - name: a\n    trigger: target\n    timeout: 5m\n"),
			want:  []string{"trigger steps cannot set timeout or idle_timeout"},
		},
		{
			name:  "trigger: with harness",
			files: withTarget("description: Bad.\nsteps:\n  - name: a\n    trigger: target\n    harness: claude\n"),
			want:  []string{"trigger steps cannot set harness, model, effort or advisor"},
		},
		{
			name: "gate: with an effort in a pipeline that extends it",
			files: map[string]string{
				"pipelines/target.yaml": "description: Target.\nsteps:\n  - name: work\n    run: true\n",
				"pipelines/base.yaml":   "description: Base.\nsteps:\n  - name: work\n    run: true\n  - name: a\n    gate: Continue?\n  - name: end\n    run: true\n",
				"pipelines/child.yaml":  "description: Child.\nextends: base\nsteps:\n  - name: a\n    effort: low\n",
			},
			want: []string{"child: step a: gate steps cannot set harness, model, effort or advisor"},
		},
		{
			name: "trigger: with an effort in a pipeline that extends it",
			files: map[string]string{
				"pipelines/target.yaml": "description: Target.\nsteps:\n  - name: work\n    run: true\n",
				"pipelines/base.yaml":   "description: Base.\nsteps:\n  - name: work\n    run: true\n  - name: a\n    trigger: target\n  - name: end\n    run: true\n",
				"pipelines/child.yaml":  "description: Child.\nextends: base\nsteps:\n  - name: a\n    effort: low\n",
			},
			want: []string{"child: step a: trigger steps cannot set harness, model, effort or advisor"},
		},
		{
			name:  "trigger: unknown key inside the mapping",
			files: withTarget("description: Bad.\nsteps:\n  - name: a\n    trigger:\n      pipeline: target\n      unknown: yes\n"),
			want:  []string{"unknown key trigger.unknown"},
		},
		{
			name:  "trigger: missing target pipeline",
			files: withTarget("description: Bad.\nsteps:\n  - name: a\n    trigger: does-not-exist\n"),
			want:  []string{`trigger references unknown pipeline "does-not-exist"`},
		},
		{
			name:  "trigger: missing required child input",
			files: withTarget("description: Bad.\nsteps:\n  - name: a\n    trigger: target\n"),
			want:  []string{`requires input "environment"`},
		},
		{
			name:  "trigger: empty required child input in vars",
			files: withTarget("description: Bad.\nsteps:\n  - name: a\n    trigger:\n      pipeline: target\n      vars:\n        environment: \"\"\n"),
			want:  []string{`requires non-empty input "environment"`},
		},
		{
			name:  "trigger: unknown child input in vars",
			files: withTarget("description: Bad.\nsteps:\n  - name: a\n    trigger:\n      pipeline: target\n      vars:\n        environment: prod\n        bogus: val\n"),
			want:  []string{`trigger var "bogus" is not an input of pipeline "target"`},
		},
		{
			name:  "trigger: reserved repo in vars",
			files: withTarget("description: Bad.\nsteps:\n  - name: a\n    trigger:\n      pipeline: target\n      vars:\n        environment: prod\n        repo: owner/other\n"),
			want:  []string{`trigger var "repo" is reserved`},
		},
		{
			name:  "trigger: oversize var value",
			files: withTarget("description: Bad.\nsteps:\n  - name: a\n    trigger:\n      pipeline: target\n      vars:\n        environment: \"" + strings.Repeat("x", MaxInputBytes+1) + "\"\n"),
			want:  []string{"at most 1024 bytes"},
		},
		{
			name:  "trigger: NUL byte in var value",
			files: withTarget("description: Bad.\nsteps:\n  - name: a\n    trigger:\n      pipeline: target\n      vars:\n        environment: \"prod\\0bad\"\n"),
			want:  []string{"must not contain NUL bytes"},
		},
		{
			name: "trigger: self cycle",
			files: map[string]string{
				"pipelines/a.yaml": "description: Self cycle.\nsteps:\n  - name: loop\n    trigger: a\n",
			},
			want: []string{"trigger cycle: a -> a"},
		},
		{
			name: "trigger: two-pipeline cycle",
			files: map[string]string{
				"pipelines/a.yaml": "description: A.\nsteps:\n  - name: go-b\n    trigger: b\n",
				"pipelines/b.yaml": "description: B.\nsteps:\n  - name: go-a\n    trigger: a\n",
			},
			want: []string{"trigger cycle: a -> b -> a"},
		},
		{
			name: "trigger: cycle through extends",
			files: map[string]string{
				"pipelines/base.yaml":  "description: Base.\nsteps:\n  - name: go-b\n    trigger: b\n",
				"pipelines/child.yaml": "extends: base\n",
				"pipelines/b.yaml":     "description: B.\nsteps:\n  - name: go-child\n    trigger: child\n",
			},
			want: []string{"trigger cycle: b -> child -> b"},
		},
		{
			name:  "trigger: empty parent default inherited by the step",
			files: withTarget("description: Bad.\ninputs:\n  environment:\n    default: \"\"\nsteps:\n  - name: kick\n    trigger: target\n"),
			want:  []string{`requires non-empty input "environment"`},
		},
		{
			name: "trigger: empty parent default from an extends input override",
			files: withTargetFiles(map[string]string{
				"pipelines/base.yaml":  "description: Base.\ninputs:\n  environment:\n    default: staging\nsteps:\n  - name: kick\n    trigger: target\n",
				"pipelines/child.yaml": "extends: base\ninputs:\n  environment:\n    default: \"\"\n",
			}),
			want: []string{`requires non-empty input "environment"`},
		},
		{
			name: "trigger: empty parent default with the step added via extends",
			files: withTargetFiles(map[string]string{
				"pipelines/base.yaml":  "description: Base.\ninputs:\n  environment:\n    default: \"\"\nsteps:\n  - name: work\n    run: true\n",
				"pipelines/child.yaml": "extends: base\nsteps:\n  - name: kick\n    trigger: target\n",
			}),
			want: []string{`requires non-empty input "environment"`},
		},
		{
			name: "trigger: empty parent default after extends clears the vars",
			files: withTargetFiles(map[string]string{
				"pipelines/base.yaml":  "description: Base.\ninputs:\n  environment:\n    default: \"\"\nsteps:\n  - name: kick\n    trigger:\n      pipeline: target\n      vars:\n        environment: prod\n",
				"pipelines/child.yaml": "extends: base\nsteps:\n  - name: kick\n    trigger:\n      vars: null\n",
			}),
			want: []string{`requires non-empty input "environment"`},
		},
		{
			name: "trigger: chained graph with an empty parent default",
			files: withTargetFiles(map[string]string{
				"pipelines/middle.yaml": "description: Middle.\ninputs:\n  environment:\n    default: staging\nsteps:\n  - name: to-target\n    trigger: target\n",
				"pipelines/entry.yaml":  "description: Entry.\ninputs:\n  environment:\n    default: \"\"\nsteps:\n  - name: to-middle\n    trigger: middle\n",
			}),
			want: []string{`requires non-empty input "environment"`},
		},
		{
			name: "trigger: chained graph with an explicit empty vars override",
			files: withTargetFiles(map[string]string{
				"pipelines/middle.yaml": "description: Middle.\ninputs:\n  environment:\n    default: staging\nsteps:\n  - name: to-target\n    trigger: target\n",
				"pipelines/entry.yaml":  "description: Entry.\nsteps:\n  - name: to-middle\n    trigger:\n      pipeline: middle\n      vars:\n        environment: \"\"\n",
			}),
			want: []string{`requires non-empty input "environment"`},
		},
		{
			name:  "on_merge: scalar rejected",
			files: withTarget("description: Bad.\non_merge: target\nsteps:\n  - name: a\n    run: true\n"),
			want:  []string{"on_merge must be a mapping or list of mappings"},
		},
		{
			name:  "on_merge: non-mapping list entry rejected",
			files: withTarget("description: Bad.\non_merge:\n  - target\nsteps:\n  - name: a\n    run: true\n"),
			want:  []string{"on_merge entry must be a mapping"},
		},
		{
			name:  "on_merge: missing pipeline in the mapping",
			files: withTarget("description: Bad.\non_merge:\n  vars:\n    environment: prod\nsteps:\n  - name: a\n    run: true\n"),
			want:  []string{"on_merge pipeline is required"},
		},
		{
			name:  "on_merge: unknown key inside the mapping",
			files: withTarget("description: Bad.\non_merge:\n  pipeline: target\n  extra: nope\nsteps:\n  - name: a\n    run: true\n"),
			want:  []string{"unknown key on_merge.extra"},
		},
		{
			name:  "on_merge: sample above 1",
			files: withTarget("description: Bad.\non_merge:\n  pipeline: target\n  sample: 1.5\nsteps:\n  - name: a\n    run: true\n"),
			want:  []string{"line 4: on_merge sample must be a number from 0 to 1"},
		},
		{
			name:  "on_merge: sample below 0",
			files: withTarget("description: Bad.\non_merge:\n  pipeline: target\n  sample: -0.1\nsteps:\n  - name: a\n    run: true\n"),
			want:  []string{"line 4: on_merge sample must be a number from 0 to 1"},
		},
		{
			name:  "on_merge: sample that is not a number",
			files: withTarget("description: Bad.\non_merge:\n  pipeline: target\n  sample: often\nsteps:\n  - name: a\n    run: true\n"),
			want:  []string{"line 4: on_merge sample must be a number from 0 to 1"},
		},
		{
			name:  "on_merge: sample in quotes",
			files: withTarget("description: Bad.\non_merge:\n  pipeline: target\n  sample: \"0.2\"\nsteps:\n  - name: a\n    run: true\n"),
			want:  []string{"line 4: on_merge sample must be a number from 0 to 1"},
		},
		{
			name:  "on_merge: sample of .nan",
			files: withTarget("description: Bad.\non_merge:\n  pipeline: target\n  sample: .nan\nsteps:\n  - name: a\n    run: true\n"),
			want:  []string{"line 4: on_merge sample must be a number from 0 to 1"},
		},
		{
			name:  "on_merge: sample twice",
			files: withTarget("description: Bad.\non_merge:\n  pipeline: target\n  sample: 0.1\n  sample: 0.2\nsteps:\n  - name: a\n    run: true\n"),
			want:  []string{"sample"},
		},
		{
			name:  "trigger: sample is only for on_merge",
			files: withTarget("description: Bad.\nsteps:\n  - name: a\n    trigger:\n      pipeline: target\n      sample: 0.2\n"),
			want:  []string{"unknown key trigger.sample"},
		},
		{
			name:  "on_merge: missing target pipeline",
			files: withTarget("description: Bad.\non_merge:\n  pipeline: does-not-exist\nsteps:\n  - name: a\n    run: true\n"),
			want:  []string{`on_merge references unknown pipeline "does-not-exist"`},
		},
		{
			name:  "on_merge: missing required input",
			files: withTarget("description: Bad.\non_merge:\n  pipeline: target\nsteps:\n  - name: a\n    run: true\n"),
			want:  []string{`requires input "environment"`},
		},
		{
			name:  "on_merge: empty required input in vars",
			files: withTarget("description: Bad.\non_merge:\n  pipeline: target\n  vars:\n    environment: \"\"\nsteps:\n  - name: a\n    run: true\n"),
			want:  []string{`requires non-empty input "environment"`},
		},
		{
			name:  "on_merge: unknown input in vars",
			files: withTarget("description: Bad.\non_merge:\n  pipeline: target\n  vars:\n    environment: prod\n    bogus: val\nsteps:\n  - name: a\n    run: true\n"),
			want:  []string{`on_merge var "bogus" is not an input of pipeline "target"`},
		},
		{
			name:  "on_merge: reserved repo in vars",
			files: withTarget("description: Bad.\non_merge:\n  pipeline: target\n  vars:\n    environment: prod\n    repo: owner/other\nsteps:\n  - name: a\n    run: true\n"),
			want:  []string{`on_merge var "repo" is reserved`},
		},
		{
			name: "on_merge: self cycle",
			files: map[string]string{
				"pipelines/a.yaml": "description: Self cycle.\non_merge:\n  pipeline: a\nsteps:\n  - name: work\n    run: true\n",
			},
			want: []string{"trigger cycle: a -> a"},
		},
		{
			name: "on_merge: two-pipeline cycle",
			files: map[string]string{
				"pipelines/a.yaml": "description: A.\non_merge:\n  pipeline: b\nsteps:\n  - name: work\n    run: true\n",
				"pipelines/b.yaml": "description: B.\non_merge:\n  pipeline: a\nsteps:\n  - name: work\n    run: true\n",
			},
			want: []string{"trigger cycle: a -> b -> a"},
		},
		{
			name: "on_merge: cycle with a trigger step",
			files: map[string]string{
				"pipelines/a.yaml": "description: A.\nsteps:\n  - name: go-b\n    trigger: b\n",
				"pipelines/b.yaml": "description: B.\non_merge:\n  pipeline: a\nsteps:\n  - name: work\n    run: true\n",
			},
			want: []string{"trigger cycle: a -> b -> a"},
		},
		{
			name: "on_merge: cycle with a trigger step via extends",
			files: map[string]string{
				"pipelines/base.yaml":  "description: Base.\non_merge:\n  pipeline: b\nsteps:\n  - name: work\n    run: true\n",
				"pipelines/child.yaml": "extends: base\n",
				"pipelines/b.yaml":     "description: B.\nsteps:\n  - name: go-child\n    trigger: child\n",
			},
			want: []string{"trigger cycle: b -> child -> b"},
		},
		{
			name:  "on_merge: empty parent default inherited by a single mapping",
			files: withTarget("description: Bad.\ninputs:\n  environment:\n    default: \"\"\non_merge:\n  pipeline: target\nsteps:\n  - name: work\n    run: true\n"),
			want:  []string{`requires non-empty input "environment"`},
		},
		{
			name:  "on_merge: empty parent default inherited by a list entry",
			files: withTarget("description: Bad.\ninputs:\n  environment:\n    default: \"\"\non_merge:\n  - pipeline: target\n    vars:\n      environment: staging\n  - pipeline: target\nsteps:\n  - name: work\n    run: true\n"),
			want:  []string{`on_merge[1] pipeline "target" requires non-empty input "environment"`},
		},
		{
			name: "on_merge: empty parent default via extends",
			files: withTargetFiles(map[string]string{
				"pipelines/base.yaml":  "description: Base.\ninputs:\n  environment:\n    default: staging\non_merge:\n  pipeline: target\nsteps:\n  - name: work\n    run: true\n",
				"pipelines/child.yaml": "extends: base\ninputs:\n  environment:\n    default: \"\"\n",
			}),
			want: []string{`requires non-empty input "environment"`},
		},
		{
			name: "on_merge: chained from a trigger with an empty parent default",
			files: withTargetFiles(map[string]string{
				"pipelines/middle.yaml": "description: Middle.\ninputs:\n  environment:\n    default: staging\non_merge:\n  pipeline: target\nsteps:\n  - name: work\n    run: true\n",
				"pipelines/entry.yaml":  "description: Entry.\ninputs:\n  environment:\n    default: \"\"\nsteps:\n  - name: kick\n    trigger: middle\n",
			}),
			want: []string{`requires non-empty input "environment"`},
		},
		{
			name: "on_merge: chained to a trigger with an empty parent default",
			files: withTargetFiles(map[string]string{
				"pipelines/middle.yaml": "description: Middle.\ninputs:\n  environment:\n    default: staging\nsteps:\n  - name: kick\n    trigger: target\n",
				"pipelines/entry.yaml":  "description: Entry.\ninputs:\n  environment:\n    default: \"\"\non_merge:\n  pipeline: middle\nsteps:\n  - name: work\n    run: true\n",
			}),
			want: []string{`requires non-empty input "environment"`},
		},
		{name: "retry: run_failed retries above the maximum", files: withRetry("run_failed: { retries: 6 }"), want: []string{"retry.run_failed.retries must be from 0 to 5, not 6"}},
		{name: "retry: negative runner_lost retries", files: withRetry("runner_lost: { retries: -1 }"), want: []string{"retry.runner_lost.retries must be from 0 to 5, not -1"}},
		{name: "retry: checks_failed backoff over an hour", files: withRetry("checks_failed: { backoff: 2h }"), want: []string{`retry.checks_failed.backoff must be a duration from 0s to 1h, such as 30s, not "2h"`}},
		{name: "retry: negative backoff", files: withRetry("run_failed: { backoff: -1s }"), want: []string{`retry.run_failed.backoff must be a duration from 0s to 1h, such as 30s, not "-1s"`}},
		{name: "retry: backoff that is not a duration", files: withRetry("run_failed: { backoff: soon }"), want: []string{`retry.run_failed.backoff must be a duration from 0s to 1h, such as 30s, not "soon"`}},
		{name: "retry: unknown policy key", files: withRetry("run_failed: { attempts: 2 }"), want: []string{"attempts"}},
		{name: "retry: usage_limit retries above the maximum", files: withRetry("usage_limit: { retries: 6 }"), want: []string{"retry.usage_limit.retries must be from 0 to 5, not 6"}},
		{name: "retry: usage_limit max_wait over a week", files: withRetry("usage_limit: { max_wait: 169h }"), want: []string{`retry.usage_limit.max_wait must be a duration from 1s to 168h, such as 24h, not "169h"`}},
		{name: "retry: usage_limit max_wait of nothing", files: withRetry("usage_limit: { max_wait: 0s }"), want: []string{`retry.usage_limit.max_wait must be a duration from 1s to 168h, such as 24h, not "0s"`}},
		{name: "retry: usage_limit backoff", files: withRetry("usage_limit: { backoff: 1m }"), want: []string{"backoff"}},
		{name: "push_guard: negative file limit", files: withPushGuard("max_files: -1"), want: []string{"push_guard.max_files must be at least 1, not -1"}},
		{name: "push_guard: no bytes at all", files: withPushGuard("max_bytes: 0"), want: []string{"push_guard.max_bytes must be at least 1, not 0"}},
		{name: "push_guard: pattern git cannot read", files: withPushGuard("protect: ['deploy/[a-']"), want: []string{"push_guard.protect:", "is not a pattern git can read"}},
		{name: "push_guard: allowed path outside the repository", files: withPushGuard("allow: ['../x']"), want: []string{"push_guard.allow:", "must be a path inside the repository"}},
		{name: "push_guard: pattern from the file system's root", files: withPushGuard("protect: [/etc/**]"), want: []string{"must be a path inside the repository"}},
		{name: "push_guard: empty pattern", files: withPushGuard("protect: ['']"), want: []string{"is not a path pattern"}},
		{name: "push_guard: unknown key", files: withPushGuard("secrets: false"), want: []string{"secrets"}},
		{name: "retry: unknown reason", files: withRetry("timed_out: { retries: 1 }"), want: []string{"timed_out"}},
		{
			name: "runs_on: bad pipeline label",
			files: map[string]string{
				"pipelines/bad.yaml": "description: Bad label.\nruns_on: [\"bad label\"]\nsteps:\n  - name: build\n    run: echo hi\n",
			},
			want: []string{"invalid label"},
		},
		{
			name: "runs_on: bad automation label",
			files: map[string]string{
				"pipelines/default.yaml": "description: Default.\nsteps:\n  - name: build\n    run: echo hi\n",
				"automations/bad.md":     "---\nrepo: owner/repo\npipeline: default\nruns_on: [-bad]\n---\nRun it.\n",
			},
			want: []string{"invalid label"},
		},
		{
			name: "isolation: unknown level",
			files: map[string]string{
				"pipelines/bad.yaml": "description: Bad isolation.\nisolation: vm\nsteps:\n  - name: build\n    run: echo build\n",
			},
			want: []string{`isolation "vm"`, "gvisor"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := loadAlone(writeFiles(t, test.files))
			if err == nil {
				t.Fatalf("Load() err = nil, want one that says %q", test.want)
			}
			for _, want := range test.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("Load() err = %v, want one that says %q", err, want)
				}
			}
			if _, sourced := FromSources(test.files); sourced == nil || sourced.Error() != err.Error() {
				t.Fatalf("FromSources() says %v, Load() says %v", sourced, err)
			}
		})
	}
}
