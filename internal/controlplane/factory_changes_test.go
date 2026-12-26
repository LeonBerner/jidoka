package controlplane_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
)

func (r *reloadable) onDisk(t *testing.T) *tsunev1.GetFactoryChangesResponse {
	t.Helper()
	return planetest.Must(t, r.Operator.Pipelines.GetFactoryChanges, &tsunev1.GetFactoryChangesRequest{})
}

func TestGetFactoryChangesIsEmptyWhileTheDirectoryMatchesTheLiveFactory(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	if changes := r.onDisk(t); !proto.Equal(changes, &tsunev1.GetFactoryChangesResponse{}) {
		t.Fatalf("changes before any edit = %v", changes)
	}
	r.files.write(t, "prompts/rules.md", "New rules v2.\n")
	if changes := r.onDisk(t); len(changes.Files) != 1 {
		t.Fatalf("changes after an edit = %v", changes)
	}
	r.reload(t)
	if changes := r.onDisk(t); !proto.Equal(changes, &tsunev1.GetFactoryChangesResponse{}) {
		t.Fatalf("changes after a reload = %v", changes)
	}
}

func TestGetFactoryChangesNamesEachFileWithItsDiffAndThePipelinesItTouches(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	runner := r.NewRunner(t, "runner-1")
	job := r.start(t, "eval-original", "default")
	completion := planetest.Succeeded("Done.")
	completion.Change = &runnerv1.Change{BaseSHA: strings.Repeat("f", 40), Files: 1, Additions: 1}
	runner.Complete(t, runner.Next(t).RunID, completion)
	r.WaitForState(t, job.Id, tsunev1.JobState_JOB_STATE_DONE)

	r.files.write(t, "agents/audit.md", "---\nharness: claude\n---\nAudit v1.\n")
	r.files.write(t, "pipelines/default.yaml", "description: Default v2.\nsteps:\n  - name: work\n    run: echo new-step\n")
	r.files.remove(t, "scripts/ours.sh")
	changes := r.onDisk(t)
	want := []*tsunev1.FactoryFileChange{
		{Path: "agents/audit.md", Kind: tsunev1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_ADDED, Diff: "--- live/agents/audit.md\n+++ candidate/agents/audit.md\n@@ -0,0 +1,4 @@\n+---\n+harness: claude\n+---\n+Audit v1.\n"},
		{Path: "pipelines/default.yaml", Kind: tsunev1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_CHANGED, Diff: "--- live/pipelines/default.yaml\n+++ candidate/pipelines/default.yaml\n@@ -1,4 +1,4 @@\n-description: Default v1.\n+description: Default v2.\n steps:\n   - name: work\n-    run: echo old-step\n+    run: echo new-step\n"},
		{Path: "scripts/ours.sh", Kind: tsunev1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_REMOVED, Diff: "--- live/scripts/ours.sh\n+++ candidate/scripts/ours.sh\n@@ -1,2 +0,0 @@\n-#!/bin/sh\n-echo check-v1\n"},
	}
	if !slices.EqualFunc(changes.Files, want, func(a, b *tsunev1.FactoryFileChange) bool { return proto.Equal(a, b) }) {
		t.Fatalf("changes = %s, want %v", prototext.Format(changes), want)
	}
	if !slices.Equal(changes.Pipelines, []string{"default"}) || changes.Candidate == "" || changes.Problem != "" || changes.RestartToApply {
		t.Fatalf("changes = %v, want the default pipeline touched and the candidate named", changes)
	}
	started, err := startEval(t, r.Plane, &tsunev1.StartEvalRequest{CandidateOnDisk: true, JobIds: []string{job.Id}, Trials: 1})
	if err != nil || started.Eval != changes.Candidate {
		t.Fatalf("an eval of the files on disk = %v, %v, want it to name the candidate %s", started, err, changes.Candidate)
	}
}

func TestGetFactoryChangesSaysWhyTheDirectoryDoesNotLoad(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	r.files.write(t, "pipelines/default.yaml", "description: [not closed\n")
	changes := r.onDisk(t)
	if len(changes.Files) != 1 || changes.Files[0].Diff == "" || changes.Problem == "" || changes.Candidate != "" || len(changes.Pipelines) != 0 {
		t.Fatalf("changes = %v, want the file's diff and why it does not load", changes)
	}
	if err := os.Symlink(filepath.Join(string(r.files), "config.yaml"), r.files.path("prompts/linked.md")); err != nil {
		t.Fatal(err)
	}
	if changes = r.onDisk(t); !strings.Contains(changes.Problem, "prompts/linked.md") || strings.Contains(changes.Problem, string(r.files)) || len(changes.Files) != 0 {
		t.Fatalf("changes = %v, want the unreadable file named inside the factory", changes)
	}
}

func TestGetFactoryChangesSaysWhatTheReloadWouldRefuse(t *testing.T) {
	r := startReloadable(t, planetest.Options{}, "server:\n  listen: 127.0.0.1:0\n  factory: factory\n  default_pipeline: legacy\n")
	r.files.remove(t, "pipelines/legacy.yaml")
	changes := r.onDisk(t)
	if len(changes.Files) != 1 || !strings.Contains(changes.Problem, `default_pipeline "legacy" is not in the factory`) || changes.Candidate != "" {
		t.Fatalf("changes = %v, want the default_pipeline named as the problem", changes)
	}
	r.refuses(t, changes.Problem)
}

func TestGetFactoryChangesLeavesOutDiffsPastItsCap(t *testing.T) {
	const mostDiffBytes = 1 << 20
	r := startReloadable(t, planetest.Options{})
	big := strings.Repeat("A line of a long prompt.\n", mostDiffBytes/2/25)
	r.files.write(t, "prompts/a.md", big)
	r.files.write(t, "prompts/b.md", big)
	r.files.write(t, "prompts/c.md", "Short.\n")
	var got []string
	for _, change := range r.onDisk(t).Files {
		got = append(got, change.Path+map[bool]string{true: " too large", false: " shown"}[change.TooLarge && change.Diff == ""])
	}
	if want := []string{"prompts/a.md shown", "prompts/b.md too large", "prompts/c.md shown"}; !slices.Equal(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
}

func TestASplitControlPlaneSaysToRestartInsteadOfReloading(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	r.files.write(t, "prompts/rules.md", "New rules v2.\n")
	split := &reloadable{Plane: r.As(t, controlplane.RoleAPI), files: r.files}
	if _, err := planetest.Call(t, split.Operator.Pipelines.Reload, &tsunev1.ReloadRequest{}); planetest.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "restart") {
		t.Fatalf("reload on an api process = %v, want FAILED_PRECONDITION saying to restart", err)
	}
	if changes := split.onDisk(t); !changes.RestartToApply || len(changes.Files) != 1 {
		t.Fatalf("changes on an api process = %v", changes)
	}
	if r.onDisk(t).RestartToApply {
		t.Fatal("a process of every role says to restart")
	}
}

func TestAFactoryFileWithAByteThatIsNotTextIsShown(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	r.files.write(t, "scripts/check.sh", "echo caf\xe9\n")
	r.files.write(t, "agents/implement.md", "---\nharness: claude\n---\nImplement caf\xe9.\n")
	r.files.write(t, "pipelines/default.yaml", "description: Default.\nsteps:\n  - name: work\n    run: check.sh\n")
	r.files.write(t, "automations/nightly.md", "---\nrepo: owner/alpha\npipeline: default\n---\nVisit the caf\xe9.\n")

	t.Run("in the changes on disk", func(t *testing.T) {
		diffs := map[string]string{}
		for _, change := range r.onDisk(t).Files {
			diffs[change.Path] = change.Diff
		}
		if !strings.Contains(diffs["scripts/check.sh"], "+echo caf\uFFFD\n") || !strings.Contains(diffs["agents/implement.md"], "+Implement caf\uFFFD.\n") || !strings.Contains(diffs["automations/nightly.md"], "+Visit the caf\uFFFD.\n") {
			t.Fatalf("diffs = %q", diffs)
		}
	})
	r.reload(t)
	t.Run("in the pipelines", func(t *testing.T) {
		listed := planetest.Must(t, r.Operator.Pipelines.ListPipelines, &tsunev1.ListPipelinesRequest{})
		scripts := listed.Pipelines[0].Steps[0].Scripts
		if len(scripts) != 1 || scripts[0].Content != "echo caf\uFFFD\n" {
			t.Fatalf("scripts = %v", scripts)
		}
	})
	t.Run("in the agents", func(t *testing.T) {
		listed := planetest.Must(t, r.Operator.Agents.ListAgents, &tsunev1.ListAgentsRequest{})
		at := slices.IndexFunc(listed.Agents, func(agent *tsunev1.Agent) bool { return agent.Name == "implement" })
		if at < 0 || !strings.Contains(listed.Agents[at].Prompt, "Implement caf\uFFFD.") {
			t.Fatalf("agents = %v", listed.Agents)
		}
	})
	t.Run("in the automations", func(t *testing.T) {
		if prompt := automationNamed(t, r.Plane, "nightly").Spec.Prompt; prompt != "Visit the caf\uFFFD." {
			t.Fatalf("prompt = %q", prompt)
		}
	})
	t.Run("in the job that an automation starts", func(t *testing.T) {
		ran, err := runAutomation(t, r.Plane, &tsunev1.RunAutomationRequest{Name: "nightly"})
		if err != nil || !ran.Created {
			t.Fatalf("run = %v, %v", ran, err)
		}
		if request := requestOf(t, r.Plane, ran.Job.Id); request != "Visit the caf\uFFFD." {
			t.Fatalf("request = %q", request)
		}
	})
}

func TestAFactoryFileNameThatIsNotTextIsNamedInTheProblem(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	if err := os.WriteFile(r.files.path("scripts/caf\xe9.sh"), []byte("echo\n"), 0o600); err != nil {
		t.Skipf("this file system takes only names that are UTF-8: %v", err)
	}
	if problem := r.onDisk(t).Problem; !strings.Contains(problem, "scripts/caf\uFFFD.sh: invalid file name") {
		t.Fatalf("problem = %q", problem)
	}
}
