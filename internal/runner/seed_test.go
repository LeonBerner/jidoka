package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSeedHomeKeepsCopiesPrivateAndKeepsOnlyTheExecuteBit(t *testing.T) {
	from, home := t.TempDir(), filepath.Join(t.TempDir(), "home")
	for path, mode := range map[string]os.FileMode{".codex/auth.json": 0o644, ".claude/skills/run.sh": 0o755, ".claude/skills/note.md": 0o664} {
		target := filepath.Join(from, path)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(path), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(target, mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := seedHome(HomeSeed{From: from, Copy: []string{".claude/skills"}}, home); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{".codex/auth.json": 0o600, ".claude/skills/run.sh": 0o700, ".claude/skills/note.md": 0o600, ".claude": 0o700} {
		info, err := os.Stat(filepath.Join(home, path))
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("%s: %v, %v, want mode %o", path, info, err, want)
		}
	}
}

func TestSeedHomeStopsAtTheSizeLimit(t *testing.T) {
	from := t.TempDir()
	big := filepath.Join(from, "Library", "big")
	if err := os.MkdirAll(filepath.Dir(big), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(big, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(big, maxSeedBytes+1); err != nil {
		t.Fatal(err)
	}
	err := seedHome(HomeSeed{From: from, Copy: []string{"Library"}}, filepath.Join(t.TempDir(), "home"))
	if err == nil || !strings.Contains(err.Error(), "more than 64 MiB") {
		t.Fatalf("error = %v", err)
	}
}

func TestSeedHomeRefusesAPathOutsideTheHome(t *testing.T) {
	for _, path := range []string{"../escape", "/etc/passwd", "."} {
		if err := seedHome(HomeSeed{From: t.TempDir(), Copy: []string{path}}, t.TempDir()); err == nil || !strings.Contains(err.Error(), "below the home directory") {
			t.Fatalf("%q: error = %v", path, err)
		}
	}
}
