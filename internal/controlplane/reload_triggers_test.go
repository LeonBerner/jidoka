package controlplane

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/identity"
	"github.com/LeonBerner/jidoka/internal/runs"
)

func TestReloadRejectsTriggerCycle(t *testing.T) {
	f := newReloadFixture(t)
	pipelinesDir := filepath.Join(f.factoryDir, "pipelines")
	if err := os.WriteFile(filepath.Join(pipelinesDir, "a.yaml"), []byte("description: A.\nsteps:\n  - name: to-b\n    trigger: b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pipelinesDir, "b.yaml"), []byte("description: B.\nsteps:\n  - name: to-a\n    trigger: a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := f.server.Reload(t.Context())
	if err == nil || !strings.Contains(err.Error(), "trigger cycle") {
		t.Fatalf("Reload() err = %v, want trigger cycle error", err)
	}
}

func TestReloadRejectsCombinedTriggerAndOnMergeCycle(t *testing.T) {
	f := newReloadFixture(t)
	pipelinesDir := filepath.Join(f.factoryDir, "pipelines")
	if err := os.WriteFile(filepath.Join(pipelinesDir, "a.yaml"), []byte("description: A.\non_merge:\n  pipeline: b\nsteps:\n  - name: work\n    run: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pipelinesDir, "b.yaml"), []byte("description: B.\nsteps:\n  - name: to-a\n    trigger: a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := f.server.Reload(t.Context())
	if err == nil || !strings.Contains(err.Error(), "trigger cycle") {
		t.Fatalf("Reload() err = %v, want trigger cycle error", err)
	}
}

func TestMidRunReloadPreservesInFlightTriggerViaHTTP(t *testing.T) {
	rf := newReloadFixture(t)
	runnerToken := rf.newToken(t, "runner-1", identity.RoleRunner)

	pipelinesDir := filepath.Join(rf.factoryDir, "pipelines")
	writeFile(t, filepath.Join(pipelinesDir, "deploy.yaml"), "description: Deploy.\ninputs:\n  env:\n    description: Target env\nsteps:\n  - name: deploy\n    run: echo deploy\n")
	writeFile(t, filepath.Join(pipelinesDir, "default.yaml"), "description: Default with trigger.\nsteps:\n  - name: build\n    run: echo build\n  - name: start-deploy\n    trigger:\n      pipeline: deploy\n      vars:\n        env: staging\n")
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusOK {
		t.Fatalf("initial reload = %d %q", status, errMsg)
	}

	parent := rf.mustRunWith(t, "mid-run-http-trigger", "default", "owner/alpha", "Ship with mid-run reload", nil)
	advance(t, rf.server.engine, parent.Id)
	runReq := rf.mustNextRun(t, runnerToken, stepsHello)

	writeFile(t, filepath.Join(pipelinesDir, "default.yaml"), "description: Default without trigger.\nsteps:\n  - name: build\n    run: echo build-v2\n")
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusOK {
		t.Fatalf("mid-run reload = %d %q", status, errMsg)
	}

	rf.mustComplete(t, runnerToken, runReq.RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Built."},
		Triggers: []runnerv1.TriggerRequest{
			{Step: "start-deploy", Pipeline: "deploy", Vars: map[string]string{"env": "staging"}},
		},
	})

	children, err := rf.store.ChildJobs(t.Context(), parent.Id)
	if err != nil || len(children) != 1 || children[0].Agent != "deploy" || children[0].Vars["env"] != "staging" {
		t.Fatalf("children after mid-run reload = %+v (err=%v), want 1 deploy child", children, err)
	}
}

func TestReloadAndHTTPRejectEmptyInheritedTriggerAndOnMergeInputs(t *testing.T) {
	rf := newReloadFixture(t)
	pipelinesDir := filepath.Join(rf.factoryDir, "pipelines")
	automationsDir := filepath.Join(rf.factoryDir, "automations")
	if err := os.MkdirAll(automationsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(pipelinesDir, "deploy.yaml"), `description: Deploy target.
inputs:
  environment:
    description: Required target environment
steps:
  - name: deploy
    run: echo deploy
`)

	writeFile(t, filepath.Join(pipelinesDir, "default.yaml"), `description: Default with empty inherited default.
inputs:
  environment:
    default: ""
steps:
  - name: build
    run: echo build
  - name: kick-deploy
    trigger: deploy
`)
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusBadRequest || !strings.Contains(errMsg, "requires non-empty input") {
		t.Fatalf("reload with empty inherited trigger default = (%d, %q), want 400 requires non-empty input", status, errMsg)
	}

	writeFile(t, filepath.Join(pipelinesDir, "default.yaml"), `description: Default with empty inherited on_merge default.
inputs:
  environment:
    default: ""
on_merge:
  pipeline: deploy
steps:
  - name: build
    run: echo build
`)
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusBadRequest || !strings.Contains(errMsg, "requires non-empty input") {
		t.Fatalf("reload with empty inherited on_merge default = (%d, %q), want 400 requires non-empty input", status, errMsg)
	}

	writeFile(t, filepath.Join(pipelinesDir, "default.yaml"), `description: Default with trigger and on_merge inheriting staging.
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
	writeFile(t, filepath.Join(pipelinesDir, "extended.yaml"), `extends: default
`)
	writeFile(t, filepath.Join(pipelinesDir, "chained.yaml"), `description: Chained entry pipeline.
inputs:
  environment:
    default: dev
steps:
  - name: kick-default
    trigger: default
`)
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusOK {
		t.Fatalf("reload with valid non-empty defaults = (%d, %q), want 200", status, errMsg)
	}

	badAutoPath := filepath.Join(automationsDir, "bad.md")
	writeFile(t, badAutoPath, "---\nrepo: owner/alpha\npipeline: default\nvars:\n  environment: \"\"\n---\nRun bad deploy.\n")
	if status, _, errMsg := rf.postReload(t, rf.token); status != http.StatusBadRequest || !strings.Contains(errMsg, "must not be empty") {
		t.Fatalf("reload with empty file automation var = (%d, %q), want 400 must not be empty", status, errMsg)
	}
	if err := os.Remove(badAutoPath); err != nil {
		t.Fatal(err)
	}

	for _, pipeline := range []string{"", "default", "extended", "chained"} {
		_, err := rf.runWith(t, "empty-override-"+pipeline, pipeline, "owner/alpha", "Empty override should be rejected", map[string]string{"environment": ""})
		if codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "must not be empty") {
			t.Fatalf("CreateJob (%q, env=\"\"): err = %v, want INVALID_ARGUMENT must not be empty", pipeline, err)
		}
	}

	deployAuto := func(inputs map[string]string) *jidokav1.AutomationSpec {
		return &jidokav1.AutomationSpec{Repository: "owner/alpha", Pipeline: "default", Prompt: "Deploy nightly", Inputs: inputs}
	}
	if _, err := rf.createAutomation(t, "deploy-auto", deployAuto(map[string]string{"environment": ""})); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "must not be empty") {
		t.Fatalf("CreateAutomation (env=\"\") err = %v, want INVALID_ARGUMENT must not be empty", err)
	}
	if _, err := rf.createAutomation(t, "deploy-auto", deployAuto(nil)); err != nil {
		t.Fatalf("CreateAutomation (default) = %v, want success", err)
	}
	if _, err := rf.updateAutomation(t, "deploy-auto", deployAuto(map[string]string{"environment": ""})); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "must not be empty") {
		t.Fatalf("UpdateAutomation (env=\"\") err = %v, want INVALID_ARGUMENT must not be empty", err)
	}
	emptyInputs := &jidokav1.PipelineInputValues{Values: map[string]string{"environment": ""}}
	if _, err := rf.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "deploy-auto", Inputs: emptyInputs}); codeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), "must not be empty") {
		t.Fatalf("RunAutomation (env=\"\") err = %v, want INVALID_ARGUMENT must not be empty", err)
	}

	runnerToken := rf.newToken(t, "runner-inherited", identity.RoleRunner)
	parent := rf.mustRunWith(t, "valid-default-inherited", "default", "owner/alpha", "Ship with inherited default", map[string]string{"notes": ""})
	advance(t, rf.server.engine, parent.Id)
	runReq := rf.mustNextRun(t, runnerToken, stepsHello)
	rf.mustComplete(t, runnerToken, runReq.RunID, runnerv1.Completion{
		State:  string(runs.Succeeded),
		Report: &runnerv1.Report{Outcome: runnerv1.OutcomeNoChange, Summary: "Done."},
		Triggers: []runnerv1.TriggerRequest{
			{Step: "kick-deploy", Pipeline: "deploy"},
		},
	})
	children, err := rf.store.ChildJobs(t.Context(), parent.Id)
	if err != nil || len(children) != 1 || children[0].Agent != "deploy" || children[0].Vars["environment"] != "staging" {
		t.Fatalf("children = %+v (err=%v), want 1 deploy child with environment=staging", children, err)
	}

	started, err := rf.runAutomation(t, &jidokav1.RunAutomationRequest{Name: "deploy-auto"})
	if err != nil || !started.Created {
		t.Fatalf("RunAutomation (default) = %v, err = %v, want a new job", started, err)
	}
	if started.Job.Inputs["environment"] != "staging" {
		t.Fatalf("automation job inputs = %+v, want environment=staging", started.Job.Inputs)
	}
}
