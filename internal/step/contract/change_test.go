package contract

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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

func TestASavedMergeKeepsItsDiffAgainstEachParent(t *testing.T) {
	const (
		text   = "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1,2 +1,2 @@\n Parent: kept\n-1\n+Parent: 1234567890123456789012345678901234567890 main\n"
		binary = "diff --git a/b b/b\nindex 1..2 100644\nGIT binary patch\nliteral 1\nIcmZPo000310RR91\n\nliteral 0\nHcmV?d00001\n\n"
	)
	sha, object := strings.Repeat("a", 40), "tree 1\nparent 2\nparent 3\n\nMerge\n\n---\nParent: 4444444444444444444444444444444444444444 main\n"
	for name, diffs := range map[string][]string{
		"text and binary": {text, binary + text, binary},
		"no change first": {"", text},
		"no change last":  {binary, ""},
		"no change":       {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			var parents []ParentChange
			for index, diff := range diffs {
				parents = append(parents, ParentChange{SHA: strings.Repeat(strconv.Itoa(index+1), 40), BaseBranch: []string{"", "main", ""}[index], Diff: diff})
			}
			change := ReadChange(SaveMerge(sha, object, parents)+SaveCommit(strings.Repeat("b", 40), "tree 2\n\nNext\n", text), "")
			if len(change.Commits) != 2 || change.Commits[0].Object != object || len(change.Commits[1].Parents) != 0 || change.Commits[1].Diff != text {
				t.Fatalf("change = %+v", change)
			}
			merge := change.Commits[0]
			if merge.Diff != "" || len(merge.Parents) != len(parents) {
				t.Fatalf("merge = %+v, want %d parents", merge, len(parents))
			}
			for index, parent := range merge.Parents {
				if parent.SHA != parents[index].SHA || parent.BaseBranch != parents[index].BaseBranch || parent.Diff != diffs[index] || len(parent.Files) != strings.Count(diffs[index], "diff --git ") {
					t.Errorf("parent %d = %+v, want %+v", index, parent, parents[index])
				}
			}
		})
	}
}

func TestASavedCommitKeepsItsObjectAndItsDiff(t *testing.T) {
	const diff = "diff --git a/a b/a\n--- a/a\n+++ b/a\n@@ -1 +1 @@\n-1\r\n+From 1234567890123456789012345678901234567890 Mon Sep 17 00:00:00 2001\n"
	first, second := strings.Repeat("a", 40), strings.Repeat("b", 64)
	for name, test := range map[string]struct{ object, subject string }{
		"plain":               {"tree 1\nauthor a <a@b> 1 +0000\n\nAdd it\n\nBody\n", "Add it"},
		"two lines":           {"tree 1\n\nAdd\nit\n\nBody\n", "Add it"},
		"a tag":               {"tree 1\n\n[PATCH] Add it\n", "[PATCH] Add it"},
		"no message":          {"tree 1\n\n", ""},
		"bytes that no UTF-8": {"tree 1\n\nGr\xfcn\r\n\x00\n", "Gr\xfcn\r \x00"},
		"a saved commit":      {"tree 1\n\nAdd it\n\n---\n" + SaveCommit(second, "tree 2\n\nOther\n", diff), "Add it"},
	} {
		t.Run(name, func(t *testing.T) {
			change := ReadChange(SaveCommit(first, test.object, diff)+SaveCommit(second, test.object, ""), diff)
			if len(change.Commits) != 2 || change.UncommittedDiff != diff || len(change.Uncommitted) != 1 {
				t.Fatalf("change = %+v", change)
			}
			for index, want := range []CommitChange{{SHA: first, Diff: diff, Files: change.Uncommitted}, {SHA: second}} {
				got := change.Commits[index]
				if got.SHA != want.SHA || got.Object != test.object || got.Subject != test.subject || got.Diff != want.Diff || len(got.Files) != len(want.Files) {
					t.Errorf("commit %d = %+v, want the object %q and the diff %q", index, got, test.object, want.Diff)
				}
			}
		})
	}
}

func TestOnlyReadCheckpointReadsASavedChange(t *testing.T) {
	field := regexp.MustCompile(`\.Worktree\b|[cC]heckpoint\.Patch\b|"(am|format-patch)"`)
	allowed := []string{
		"api/runner/v1/protocol.go",
		"internal/step/contract/change.go",
		"internal/runner/checkpoint.go",
		"internal/jobs/store/run_checkpoints.go",
		"internal/jobs/store/run_complete.go",
		"internal/ship/push.go",
	}
	root := filepath.Join("..", "..", "..")
	for _, folder := range []string{"api", "cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, folder), func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			name, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			body, err := os.ReadFile(path)
			if name = filepath.ToSlash(name); field.Match(body) && !slices.Contains(allowed, name) && !strings.HasSuffix(name, ".sql.go") {
				t.Errorf("%s reads a saved change itself; use contract.ReadCheckpoint", name)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
