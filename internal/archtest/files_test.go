package archtest

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// trackedFiles also opens the git index. Go caches a passing test keyed on the files the test
// opened, and only the index changes when a file is added or removed.
func trackedFiles(t *testing.T) map[string][]byte {
	t.Helper()
	gitDir := strings.TrimSpace(git(t, "rev-parse", "--absolute-git-dir"))
	if _, err := os.ReadFile(filepath.Join(gitDir, "index")); err != nil {
		t.Fatalf("read the git index: %v", err)
	}
	files := map[string][]byte{}
	for _, name := range strings.Split(git(t, "ls-files", "-z"), "\x00") {
		if name == "" {
			continue
		}
		content, err := os.ReadFile("../../" + name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		files[name] = content
	}
	if len(files) < 100 {
		t.Fatalf("git ls-files found %d files, which means it did not list the repository", len(files))
	}
	return files
}

func git(t *testing.T, args ...string) string {
	t.Helper()
	command := exec.Command("git", args...)
	command.Dir = "../.."
	output, err := command.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			t.Fatalf("git %s: %v\n%s", args[0], err, exitErr.Stderr)
		}
		t.Fatalf("git %s: %v", args[0], err)
	}
	return string(output)
}
