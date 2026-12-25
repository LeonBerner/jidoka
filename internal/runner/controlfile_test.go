package runner

import (
	"os"
	"path/filepath"
	"testing"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

func TestControlFilesNeverFollowALinkOutOfTheControlDirectory(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "runner.token")
	if err := os.WriteFile(secret, []byte("mch_secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	control := t.TempDir()
	for _, name := range []string{"result.md", contract.PatchFile, "assumptions.md"} {
		if err := os.Symlink(secret, filepath.Join(control, name)); err != nil {
			t.Fatal(err)
		}
	}
	if body, err := readControlFile(control, "result.md"); err == nil || body != "" {
		t.Errorf("readControlFile through a link = %q, %v", body, err)
	}
	if patch := savedPatch(control); patch != nil {
		t.Errorf("savedPatch through a link = %q", patch)
	}
	if files, err := readCheckpointControlFiles(control); err != nil || len(files) != 0 {
		t.Errorf("readCheckpointControlFiles through links = %v, %v", files, err)
	}
	if _, err := readCheckpointControlFiles(control, "result.md"); err == nil {
		t.Error("readCheckpointControlFiles read a gate's details through a link")
	}

	elsewhere := t.TempDir()
	if err := os.WriteFile(filepath.Join(elsewhere, "result.md"), []byte("mch_secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), "control")
	if err := os.Symlink(elsewhere, linked); err != nil {
		t.Fatal(err)
	}
	if body, err := readControlFile(linked, "result.md"); err == nil || body != "" {
		t.Errorf("readControlFile in a linked directory = %q, %v", body, err)
	}
}

func TestControlFilesReadRegularFilesUpToTheirLimit(t *testing.T) {
	control := t.TempDir()
	if err := os.WriteFile(filepath.Join(control, "result.md"), []byte("  Done.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if body, err := readControlFile(control, "result.md"); err != nil || body != "Done." {
		t.Fatalf("readControlFile = %q, %v", body, err)
	}
	if body, err := readControlFile(control, "missing.md"); err != nil || body != "" {
		t.Fatalf("readControlFile of a missing file = %q, %v", body, err)
	}
	big := make([]byte, maxControlFile+1)
	if err := os.WriteFile(filepath.Join(control, "big.md"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readControlFile(control, "big.md"); err == nil {
		t.Fatal("readControlFile read a file over its limit")
	}
	if err := os.WriteFile(filepath.Join(control, contract.PatchFile), []byte("patch"), 0o600); err != nil {
		t.Fatal(err)
	}
	if patch := savedPatch(control); string(patch) != "patch" {
		t.Fatalf("savedPatch = %q", patch)
	}
}

func TestTotalsAddUpWhatTheStagesReported(t *testing.T) {
	if tokens, cost := totals([]runnerv1.StageResult{{Name: "build"}}); tokens != nil || cost != nil {
		t.Fatalf("totals of nothing = %v, %v", tokens, cost)
	}
	tokens, cost := totals([]runnerv1.StageResult{
		{Name: "plan", Tokens: new(int64(100)), Cost: new(0.25)}, {Name: "build"}, {Name: "review", Tokens: new(int64(40)), Cost: new(0.05)},
	})
	if tokens == nil || *tokens != 140 || cost == nil || *cost != 0.3 {
		t.Fatalf("totals = %v, %v", tokens, cost)
	}
}
