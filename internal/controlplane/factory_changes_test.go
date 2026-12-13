package controlplane

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/factory"
)

// factoryChanges asks the control plane how its factory directory differs from
// the factory it runs.
func (rf *reloadFixture) factoryChanges(t *testing.T) *jidokav1.GetFactoryChangesResponse {
	t.Helper()
	response, err := rf.pipelineClient().GetFactoryChanges(t.Context(), withToken(connect.NewRequest(&jidokav1.GetFactoryChangesRequest{}), rf.token))
	if err != nil {
		t.Fatal(err)
	}
	return response.Msg
}

func TestGetFactoryChangesIsEmptyWhileTheDirectoryMatchesTheLiveFactory(t *testing.T) {
	rf := newReloadFixture(t)
	if changes := rf.factoryChanges(t); !proto.Equal(changes, &jidokav1.GetFactoryChangesResponse{}) {
		t.Fatalf("changes before any edit = %v", changes)
	}
	writeFile(t, filepath.Join(rf.factoryDir, "prompts", "rules.md"), "New rules v2.\n")
	if changes := rf.factoryChanges(t); len(changes.Files) != 1 {
		t.Fatalf("changes after an edit = %v", changes)
	}
	if _, err := rf.reloadAs(t, rf.token); err != nil {
		t.Fatal(err)
	}
	if changes := rf.factoryChanges(t); !proto.Equal(changes, &jidokav1.GetFactoryChangesResponse{}) {
		t.Fatalf("changes after a reload = %v", changes)
	}
}

func TestGetFactoryChangesNamesEachFileWithItsDiffAndThePipelinesItTouches(t *testing.T) {
	rf := newReloadFixture(t)
	writeFile(t, filepath.Join(rf.factoryDir, "agents", "review.md"), "---\nharness: claude\n---\nReview v1.\n")
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "default.yaml"), "description: Default v2.\nsteps:\n  - name: work\n    run: echo new-step\n")
	if err := os.Remove(filepath.Join(rf.factoryDir, "scripts", "check.sh")); err != nil {
		t.Fatal(err)
	}

	changes := rf.factoryChanges(t)
	sources, err := factory.ReadSources(rf.factoryDir)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := rf.server.engine.Candidate(sources)
	if err != nil {
		t.Fatal(err)
	}
	requireProtos(t, []*jidokav1.FactoryFileChange{
		{Path: "agents/review.md", Kind: jidokav1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_ADDED, Diff: "--- live/agents/review.md\n+++ candidate/agents/review.md\n@@ -0,0 +1,4 @@\n+---\n+harness: claude\n+---\n+Review v1.\n"},
		{Path: "pipelines/default.yaml", Kind: jidokav1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_CHANGED, Diff: "--- live/pipelines/default.yaml\n+++ candidate/pipelines/default.yaml\n@@ -1,4 +1,4 @@\n-description: Default v1.\n+description: Default v2.\n steps:\n   - name: work\n-    run: echo old-step\n+    run: echo new-step\n"},
		{Path: "scripts/check.sh", Kind: jidokav1.FactoryFileChangeKind_FACTORY_FILE_CHANGE_KIND_REMOVED, Diff: "--- live/scripts/check.sh\n+++ candidate/scripts/check.sh\n@@ -1,2 +0,0 @@\n-#!/bin/sh\n-echo check-v1\n"},
	}, changes.Files)
	if !slices.Equal(changes.Pipelines, []string{"default"}) || changes.Candidate != candidate.Hash || changes.Problem != "" || changes.RestartToApply {
		t.Fatalf("changes = %v, want the default pipeline touched and the candidate named %s", changes, candidate.Hash)
	}
}

func TestGetFactoryChangesSaysWhyTheDirectoryDoesNotLoad(t *testing.T) {
	rf := newReloadFixture(t)
	writeFile(t, filepath.Join(rf.factoryDir, "pipelines", "default.yaml"), "description: [not closed\n")
	changes := rf.factoryChanges(t)
	if len(changes.Files) != 1 || changes.Files[0].Diff == "" || changes.Problem == "" || changes.Candidate != "" || len(changes.Pipelines) != 0 {
		t.Fatalf("changes = %v, want the file's diff and why it does not load", changes)
	}

	// A file the factory cannot even read is named by its path in the factory,
	// not on the control plane's machine.
	if err := os.Symlink(filepath.Join(rf.dir, "config.yaml"), filepath.Join(rf.factoryDir, "prompts", "linked.md")); err != nil {
		t.Fatal(err)
	}
	changes = rf.factoryChanges(t)
	if !strings.Contains(changes.Problem, "prompts/linked.md") || strings.Contains(changes.Problem, rf.dir) || len(changes.Files) != 0 {
		t.Fatalf("changes = %v, want the unreadable file named inside the factory", changes)
	}
}

// The candidate is checked against the live config.yaml too, so a change the
// reload would refuse shows its problem before anyone presses Reload.
func TestGetFactoryChangesSaysWhatTheReloadWouldRefuse(t *testing.T) {
	rf := newReloadFixture(t)
	if err := os.Remove(filepath.Join(rf.factoryDir, "pipelines", "default.yaml")); err != nil {
		t.Fatal(err)
	}
	changes := rf.factoryChanges(t)
	if len(changes.Files) != 1 || !strings.Contains(changes.Problem, `default_pipeline "default" is not in the factory`) || changes.Candidate != "" {
		t.Fatalf("changes = %v, want the default_pipeline named as the problem", changes)
	}
	if _, err := rf.reloadAs(t, rf.token); err == nil || !strings.Contains(err.Error(), changes.Problem) {
		t.Fatalf("reload = %v, want it refused with %q", err, changes.Problem)
	}
}

func TestGetFactoryChangesLeavesOutDiffsPastItsCap(t *testing.T) {
	rf := newReloadFixture(t)
	big := strings.Repeat("A line of a long prompt.\n", maxFactoryDiffBytes/2/25)
	writeFile(t, filepath.Join(rf.factoryDir, "prompts", "a.md"), big)
	writeFile(t, filepath.Join(rf.factoryDir, "prompts", "b.md"), big)
	writeFile(t, filepath.Join(rf.factoryDir, "prompts", "c.md"), "Short.\n")
	changes := rf.factoryChanges(t)
	shown := func(change *jidokav1.FactoryFileChange) string {
		return change.Path + map[bool]string{true: " too large", false: " shown"}[change.TooLarge && change.Diff == ""]
	}
	var got []string
	for _, change := range changes.Files {
		got = append(got, shown(change))
	}
	if want := []string{"prompts/a.md shown", "prompts/b.md too large", "prompts/c.md shown"}; !slices.Equal(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
}

// A process of one role loaded the factory itself, so it neither reloads nor
// claims the changes are its to apply.
func TestASplitControlPlaneSaysToRestartInsteadOfReloading(t *testing.T) {
	rf := newReloadFixture(t)
	writeFile(t, filepath.Join(rf.factoryDir, "prompts", "rules.md"), "New rules v2.\n")
	api := httptest.NewServer(rf.server.handler(RoleAPI))
	t.Cleanup(api.Close)
	client := jidokav1connect.NewPipelineServiceClient(api.Client(), api.URL+"/api")

	_, err := client.Reload(t.Context(), withToken(connect.NewRequest(&jidokav1.ReloadRequest{}), rf.token))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "restart") {
		t.Fatalf("reload on an api process = %v, want FAILED_PRECONDITION saying to restart", err)
	}
	response, err := client.GetFactoryChanges(t.Context(), withToken(connect.NewRequest(&jidokav1.GetFactoryChangesRequest{}), rf.token))
	if err != nil || !response.Msg.RestartToApply || len(response.Msg.Files) != 1 {
		t.Fatalf("changes on an api process = %v, %v", response, err)
	}
	if rf.factoryChanges(t).RestartToApply {
		t.Fatal("a process of every role says to restart")
	}
}
