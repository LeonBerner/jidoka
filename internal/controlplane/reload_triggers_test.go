package controlplane_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
)

func TestReloadRejectsTriggerCycle(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	r.files.write(t, "pipelines/a.yaml", "description: A.\nsteps:\n  - name: to-b\n    trigger: b\n")
	r.files.write(t, "pipelines/b.yaml", "description: B.\nsteps:\n  - name: to-a\n    trigger: a\n")
	r.refuses(t, "trigger cycle")
}

func TestReloadRejectsCombinedTriggerAndOnMergeCycle(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	r.files.write(t, "pipelines/a.yaml", "description: A.\non_merge:\n  pipeline: b\nsteps:\n  - name: work\n    run: true\n")
	r.files.write(t, "pipelines/b.yaml", "description: B.\nsteps:\n  - name: to-a\n    trigger: a\n")
	r.refuses(t, "trigger cycle")
}

func startsADeploy(t *testing.T, r *reloadable, parent, run, step string, runner *planetest.Runner, vars map[string]string) map[string]string {
	t.Helper()
	completion := planetest.Succeeded("Built.")
	completion.Triggers = []runnerv1.TriggerRequest{{Step: step, Pipeline: "deploy", Vars: vars}}
	runner.Complete(t, run, completion)
	child := r.Job(t, r.WaitForChildren(t, parent, 1)[0].Id).Job
	if child.Pipeline != "deploy" {
		t.Fatalf("child = %v, want a deploy", child)
	}
	return child.Inputs
}

func TestMidRunReloadPreservesInFlightTriggerViaHTTP(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	r.files.write(t, "pipelines/deploy.yaml", "description: Deploy.\ninputs:\n  env:\n    description: Target env\nsteps:\n  - name: deploy\n    run: echo deploy\n")
	r.files.write(t, "pipelines/default.yaml", "description: Default with trigger.\nsteps:\n  - name: build\n    run: echo build\n  - name: start-deploy\n    trigger:\n      pipeline: deploy\n      vars:\n        env: staging\n")
	r.reload(t)
	parent := r.start(t, "mid-run-http-trigger", "default")
	runner := r.NewRunner(t, "runner-1")
	run := runner.Next(t)

	r.files.write(t, "pipelines/default.yaml", "description: Default without trigger.\nsteps:\n  - name: build\n    run: echo build-v2\n")
	r.reload(t)
	if inputs := startsADeploy(t, r, parent.Id, run.RunID, "start-deploy", runner, map[string]string{"env": "staging"}); inputs["env"] != "staging" {
		t.Fatalf("inputs of the child after a mid-run reload = %v, want env=staging", inputs)
	}
}

func TestReloadAndHTTPRejectEmptyInheritedTriggerAndOnMergeInputs(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	r.files.write(t, "pipelines/deploy.yaml", `description: Deploy target.
inputs:
  environment:
    description: Required target environment
steps:
  - name: deploy
    run: echo deploy
`)
	r.files.write(t, "pipelines/default.yaml", `description: Default with empty inherited default.
inputs:
  environment:
    default: ""
steps:
  - name: build
    run: echo build
  - name: kick-deploy
    trigger: deploy
`)
	r.refuses(t, "requires non-empty input")
	r.files.write(t, "pipelines/default.yaml", `description: Default with empty inherited on_merge default.
inputs:
  environment:
    default: ""
on_merge:
  pipeline: deploy
steps:
  - name: build
    run: echo build
`)
	r.refuses(t, "requires non-empty input")

	r.files.write(t, "pipelines/default.yaml", `description: Default with trigger and on_merge inheriting staging.
inputs:
  environment:
    default: staging
  notes:
    default: ""
on_merge:
  pipeline: deploy
steps:
  - name: build
    run: echo build
  - name: kick-deploy
    trigger: deploy
`)
	r.files.write(t, "pipelines/extended.yaml", "extends: default\n")
	r.files.write(t, "pipelines/chained.yaml", `description: Chained entry pipeline.
inputs:
  environment:
    default: dev
steps:
  - name: kick-default
    trigger: default
`)
	r.reload(t)

	r.files.write(t, "automations/bad.md", "---\nrepo: owner/alpha\npipeline: default\nvars:\n  environment: \"\"\n---\nRun bad deploy.\n")
	r.refuses(t, "must not be empty")
	r.files.remove(t, "automations/bad.md")

	empty := func(what string, err error) {
		t.Helper()
		if planetest.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "must not be empty") {
			t.Fatalf("%s with an empty environment: err = %v, want INVALID_ARGUMENT must not be empty", what, err)
		}
	}
	withInputs := func(key, pipeline string, inputs map[string]string) *jidokav1.CreateJobRequest {
		request := planetest.NewJob(key)
		request.Repository, request.Pipeline, request.Inputs = "owner/alpha", pipeline, inputs
		return request
	}
	for _, pipeline := range []string{"", "default", "extended", "chained"} {
		_, err := planetest.Call(t, r.Operator.Jobs.CreateJob, withInputs("empty-override-"+pipeline, pipeline, map[string]string{"environment": ""}))
		empty("CreateJob "+pipeline, err)
	}
	deploys := func(inputs map[string]string) *jidokav1.AutomationSpec {
		return &jidokav1.AutomationSpec{Repository: "owner/alpha", Pipeline: "default", Prompt: "Deploy nightly", Inputs: inputs}
	}
	nothing := map[string]string{"environment": ""}
	_, err := createAutomation(t, r.Plane, "deploy-auto", deploys(nothing))
	empty("CreateAutomation", err)
	if _, err := createAutomation(t, r.Plane, "deploy-auto", deploys(nil)); err != nil {
		t.Fatalf("CreateAutomation (default) = %v, want success", err)
	}
	_, err = updateAutomation(t, r.Plane, "deploy-auto", deploys(nothing))
	empty("UpdateAutomation", err)
	_, err = runAutomation(t, r.Plane, &jidokav1.RunAutomationRequest{Name: "deploy-auto", Inputs: &jidokav1.PipelineInputValues{Values: nothing}})
	empty("RunAutomation", err)

	parent := r.StartJob(t, withInputs("valid-default-inherited", "default", map[string]string{"notes": ""}))
	runner := r.NewRunner(t, "runner-inherited")
	if inputs := startsADeploy(t, r, parent.Id, runner.Next(t).RunID, "kick-deploy", runner, nil); inputs["environment"] != "staging" {
		t.Fatalf("inputs of the child = %v, want environment=staging", inputs)
	}
	started, err := runAutomation(t, r.Plane, &jidokav1.RunAutomationRequest{Name: "deploy-auto"})
	if err != nil || !started.Created || started.Job.Inputs["environment"] != "staging" {
		t.Fatalf("RunAutomation (default) = %v, err = %v, want a new job with environment=staging", started, err)
	}
}
