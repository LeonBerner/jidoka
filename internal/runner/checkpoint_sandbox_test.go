//go:build darwin || linux

package runner

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/LeonBerner/jidoka/internal/sandbox"
)

// The runner runs git on a sandboxed run's workspace inside the run's own
// sandbox, and a checkpoint still captures everything a step left.
func TestCheckpointCapturesASandboxedWorkspaceInsideTheSandbox(t *testing.T) {
	confined, err := sandbox.New(sandbox.Options{Home: t.TempDir()})
	if err != nil {
		t.Skipf("no sandbox here: %v", err)
	}
	bare := initBareRemote(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	directory, control := filepath.Join(root, "workspace"), filepath.Join(root, "control")
	for _, dir := range []string{directory, control} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	runTestGit(t, directory, "clone", "--quiet", bare, ".")
	runTestGit(t, directory, "switch", "-qc", "jidoka/j_1")
	if err := os.WriteFile(filepath.Join(directory, "feature.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, directory, "add", "feature.txt")
	runTestGit(t, directory, "commit", "-qm", "Feature")
	if err := os.WriteFile(filepath.Join(directory, "README.md"), []byte("uncommitted\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	policy, environment, err := confined.Prepare(root, nil, append(os.Environ(), "HOME="+filepath.Join(root, "home")))
	if err != nil {
		t.Fatal(err)
	}
	cp, err := captureCheckpoint(Workspace{Directory: directory, Control: control, Environment: environment, Sandbox: policy}, "jidoka/j_1", "main", "review")
	if err != nil {
		t.Fatalf("captureCheckpoint: %v", err)
	}
	if len(cp.Patch) == 0 || len(cp.Worktree) == 0 {
		t.Fatalf("checkpoint is missing commits or worktree: patch %d bytes, worktree %d bytes", len(cp.Patch), len(cp.Worktree))
	}
}
