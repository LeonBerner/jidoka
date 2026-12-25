package contract

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Job", "-c", "user.email=job@example.com", "-c", "init.defaultBranch=main", "-c", "commit.gpgsign=false"}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func names(files []FileChange) []string {
	var found []string
	for _, file := range files {
		found = append(found, file.Path)
	}
	return found
}

func TestReadChangeReadsWhatGitWrites(t *testing.T) {
	repo := t.TempDir()
	run(t, repo, "init", "--quiet")
	write(t, filepath.Join(repo, "notes.txt"), "one\ntwo\nthree\n")
	write(t, filepath.Join(repo, "gone.txt"), "bye\n")
	write(t, filepath.Join(repo, "old name.txt"), "same\nsame\nsame\nsame\n")
	run(t, repo, "add", ".")
	run(t, repo, "commit", "--quiet", "-m", "Start")
	base := run(t, repo, "rev-parse", "HEAD")

	write(t, filepath.Join(repo, "notes.txt"), "one\n2\nthree\n-- a dashed line\n")
	run(t, repo, "rm", "--quiet", "gone.txt")
	run(t, repo, "mv", "old name.txt", "new name.txt")
	message := "Größere Änderung with a subject that is long enough for git to fold it over two lines\n\nIt quotes a diff:\n\ndiff --git a/fake.go b/fake.go\n@@ -1 +1 @@\n-x\n+y\n"
	run(t, repo, "commit", "--quiet", "-a", "-m", message)
	first := run(t, repo, "rev-parse", "HEAD")
	write(t, filepath.Join(repo, "é.bin"), "\x00\x01\x02")
	run(t, repo, "add", ".")
	run(t, repo, "commit", "--quiet", "-m", "Add a binary")
	patch := run(t, repo, "format-patch", "--stdout", "--binary", base+"..HEAD")

	write(t, filepath.Join(repo, "notes.txt"), "zero\none\n2\nthree\n-- a dashed line\nno newline")
	write(t, filepath.Join(repo, "added.txt"), "new\n")
	run(t, repo, "add", ".")
	uncommitted := run(t, repo, "diff", "--cached", "--binary", "HEAD")

	change := ReadChange(patch, uncommitted)
	if len(change.Commits) != 2 || change.Commits[0].SHA != first || change.Commits[1].Subject != "Add a binary" {
		t.Fatalf("commits = %+v", change.Commits)
	}
	commit := change.Commits[0]
	if want := "Größere Änderung with a subject that is long enough for git to fold it over two lines"; commit.Subject != want {
		t.Fatalf("subject = %q, want %q", commit.Subject, want)
	}
	if got := names(commit.Files); !slices.Equal(got, []string{"gone.txt", "new name.txt", "notes.txt"}) {
		t.Fatalf("files = %q, want no file from the message", got)
	}
	if gone, moved, edited := commit.Files[0], commit.Files[1], commit.Files[2]; gone.Kind != FileDeleted || moved.Kind != FileRenamed || moved.OldPath != "old name.txt" || edited.Kind != FileModified || edited.OldPath != "" {
		t.Fatalf("files = %+v", commit.Files)
	}
	if binary := change.Commits[1].Files; len(binary) != 1 || !binary[0].Binary || binary[0].Path != "é.bin" || binary[0].Kind != FileAdded || len(binary[0].Hunks) != 0 {
		t.Fatalf("binary = %+v", binary)
	}
	if got := names(change.Uncommitted); !slices.Equal(got, []string{"added.txt", "notes.txt"}) {
		t.Fatalf("uncommitted = %q", got)
	}

	for _, test := range []struct {
		file FileChange
		line int
		old  bool
		want string
		ok   bool
	}{
		{commit.Files[2], 2, false, "2", true},
		{commit.Files[2], 2, true, "two", true},
		{commit.Files[2], 3, true, "three", true},
		{commit.Files[2], 4, false, "-- a dashed line", true},
		{commit.Files[2], 4, true, "", false},
		{commit.Files[0], 1, true, "bye", true},
		{commit.Files[0], 1, false, "", false},
		{change.Uncommitted[1], 1, false, "zero", true},
		{change.Uncommitted[1], 6, false, "no newline", true},
		{change.Uncommitted[1], 7, false, "", false},
	} {
		if got, ok := test.file.Line(test.line, test.old); got != test.want || ok != test.ok {
			t.Errorf("%s line %d (old %v) = %q, %v; want %q, %v", test.file.Path, test.line, test.old, got, ok, test.want, test.ok)
		}
	}
}

func TestReadChangeOfNothingIsEmpty(t *testing.T) {
	if change := ReadChange("", ""); len(change.Commits) != 0 || len(change.Uncommitted) != 0 {
		t.Fatalf("change = %+v", change)
	}
	if change := ReadChange("not a patch\n", "nor a diff\n"); len(change.Commits) != 0 || len(change.Uncommitted) != 0 {
		t.Fatalf("change = %+v", change)
	}
}
