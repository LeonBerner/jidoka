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

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/controlplane"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
)

func (r *reloadable) onDisk(t *testing.T) *jidokav1.GetFactoryChangesResponse {
	t.Helper()
	return planetest.Must(t, r.Operator.Pipelines.GetFactoryChanges, &jidokav1.GetFactoryChangesRequest{})
}

func TestGetFactoryChangesIsEmptyWhileTheDirectoryMatchesTheLiveFactory(t *testing.T) {
	r := startReloadable(t, planetest.Options{})
	if changes := r.onDisk(t); !proto.Equal(changes, &jidokav1.GetFactoryChangesResponse{}) {
		t.Fatalf("changes before any edit = %v", changes)
	}
	r.files.write(t, "prompts/rules.md", "New rules v2.\n")
	if changes := r.onDisk(t); len(changes.Files) != 1 {
		t.Fatalf("changes after an edit = %v", changes)
	}
	r.reload(t)
	if changes := r.onDisk(t); !proto.Equal(changes, &jidokav1.GetFactoryChangesResponse{}) {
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
	r.WaitForState(t, job.Id, jidokav1.JobState_JOB_STATE_DONE)

	r.files.write(t, "agents/review.md", "---\nharness: claude\n---\nReview v1.\n")
	r.files.write(t, "pipelines/default.yaml", "description: Default v2.\nsteps:\n  - name: work\n    run: echo new-step\n")
	r.files.remove(t, "scripts/check.sh")
	changes := r.onDisk(t)
	want := []*jidokav1.FactoryFileChange{
		{Path: "agents/review.md", Kind: jidokav1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_ADDED, Diff: "--- live/agents/review.md\n+++ candidate/agents/review.md\n@@ -0,0 +1,4 @@\n+---\n+harness: claude\n+---\n+Review v1.\n"},
		{Path: "pipelines/default.yaml", Kind: jidokav1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_CHANGED, Diff: "--- live/pipelines/default.yaml\n+++ candidate/pipelines/default.yaml\n@@ -1,4 +1,4 @@\n-description: Default v1.\n+description: Default v2.\n steps:\n   - name: work\n-    run: echo old-step\n+    run: echo new-step\n"},
		{Path: "scripts/check.sh", Kind: jidokav1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_REMOVED, Diff: "--- live/scripts/check.sh\n+++ candidate/scripts/check.sh\n@@ -1,2 +0,0 @@\n-#!/bin/sh\n-echo check-v1\n"},
	}
	if !slices.EqualFunc(changes.Files, want, func(a, b *jidokav1.FactoryFileChange) bool { return proto.Equal(a, b) }) {
		t.Fatalf("changes = %s, want %v", prototext.Format(changes), want)
	}
	if !slices.Equal(changes.Pipelines, []string{"default"}) || changes.Candidate == "" || changes.Problem != "" || changes.RestartToApply {
		t.Fatalf("changes = %v, want the default pipeline touched and the candidate named", changes)
	}
	started, err := startEval(t, r.Plane, &jidokav1.StartEvalRequest{CandidateOnDisk: true, JobIds: []string{job.Id}, Trials: 1})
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
	r := startReloadable(t, planetest.Options{})
	r.files.remove(t, "pipelines/default.yaml")
	changes := r.onDisk(t)
	if len(changes.Files) != 1 || !strings.Contains(changes.Problem, `default_pipeline "default" is not in the factory`) || changes.Candidate != "" {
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
	if _, err := planetest.Call(t, split.Operator.Pipelines.Reload, &jidokav1.ReloadRequest{}); planetest.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "restart") {
		t.Fatalf("reload on an api process = %v, want FAILED_PRECONDITION saying to restart", err)
	}
	if changes := split.onDisk(t); !changes.RestartToApply || len(changes.Files) != 1 {
		t.Fatalf("changes on an api process = %v", changes)
	}
	if r.onDisk(t).RestartToApply {
		t.Fatal("a process of every role says to restart")
	}
}
