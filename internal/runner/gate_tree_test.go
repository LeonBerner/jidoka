package runner

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

const gateBaseScript = `
printf 'one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\nten\n' > lines.txt
printf 'one\r\ntwo\r\nthree\r\n' > dos.txt
printf '#!/bin/sh\necho hello from a script\n' > tool.sh
mkdir docs && printf 'a guide\nwith lines\nto keep\n' > docs/guide.md
git add . && git commit --quiet -m "Add files" && git push --quiet origin main
`

func gateRemote(t *testing.T) string {
	t.Helper()
	bare := initBareRemote(t)
	seed := t.TempDir()
	runTestGit(t, seed, "clone", "--quiet", bare, ".")
	runTestShell(t, seed, gateBaseScript)
	return bare
}

func runTestShell(t *testing.T, dir, script string) {
	t.Helper()
	command := exec.Command("sh", "-ec", script)
	command.Dir = dir
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=tester", "GIT_AUTHOR_EMAIL=tester@example.test", "GIT_COMMITTER_NAME=tester", "GIT_COMMITTER_EMAIL=tester@example.test"}
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
}

type fileOnDisk struct {
	kind fs.FileMode
	body string
}

func filesIn(t *testing.T, dir string) map[string]fileOnDisk {
	t.Helper()
	files := map[string]fileOnDisk{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Name() == ".git" {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			files[name] = fileOnDisk{kind: fs.ModeSymlink, body: target}
			return err
		}
		body, err := os.ReadFile(path)
		files[name] = fileOnDisk{kind: info.Mode() & 0o100, body: string(body)}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func asTheGateShows(files map[string]fileOnDisk) map[string]string {
	// The gate shows no line endings, and only the name of a binary file.
	found := map[string]string{}
	for name, file := range files {
		found[name] = strings.ReplaceAll(file.body, "\r\n", "\n")
		if strings.Contains(file.body, "\x00") {
			found[name] = "a binary file"
		}
	}
	return found
}

func applyShown(t *testing.T, tree map[string]string, files []contract.FileChange) {
	t.Helper()
	before := maps.Clone(tree)
	for _, file := range files {
		from := file.Path
		if file.OldPath != "" {
			from = file.OldPath
		}
		if file.Kind == contract.FileRenamed {
			delete(tree, from)
		}
		if file.Kind == contract.FileAdded {
			before[from] = ""
		}
		old := strings.SplitAfter(before[from], "\n")
		var body strings.Builder
		at := 0
		for _, hunk := range file.Hunks {
			start := max(hunk.OldStart-1, 0)
			if hunk.OldStart > 0 && !slices.ContainsFunc(hunk.Lines, func(line string) bool { return line[0] == ' ' || line[0] == '-' }) {
				start = hunk.OldStart
			}
			if start < at || start > len(old) {
				t.Fatalf("the gate shows a hunk of %q at line %d, which the file does not have", file.Path, hunk.OldStart)
			}
			body.WriteString(strings.Join(old[at:start], ""))
			at = start
			for index, line := range hunk.Lines {
				noNewline := index+1 < len(hunk.Lines) && hunk.Lines[index+1][0] == '\\'
				ending := "\n"
				if noNewline {
					ending = ""
				}
				switch line[0] {
				case '+':
					body.WriteString(line[1:] + ending)
				case '-':
					at++
				case ' ':
					body.WriteString(line[1:] + ending)
					at++
				}
			}
		}
		body.WriteString(strings.Join(old[min(at, len(old)):], ""))
		switch {
		case file.Kind == contract.FileDeleted:
			delete(tree, file.Path)
		case file.Binary:
			tree[file.Path] = "a binary file"
		default:
			tree[file.Path] = body.String()
		}
	}
}

func shownAtTheGate(t *testing.T, base map[string]string, checkpoint *runnerv1.Checkpoint) map[string]string {
	t.Helper()
	change := contract.ReadCheckpoint(checkpoint)
	tree := maps.Clone(base)
	for _, commit := range change.Commits {
		applyShown(t, tree, againstParents(commit)[0].Files)
	}
	applyShown(t, tree, change.Uncommitted)
	return tree
}

func checkSameFiles[F comparable](t *testing.T, what string, got, want map[string]F) {
	t.Helper()
	for _, name := range slices.Sorted(maps.Keys(got)) {
		if expected, ok := want[name]; !ok {
			t.Errorf("%s: %q is there, and it should not be", what, name)
		} else if got[name] != expected {
			t.Errorf("%s: %q = %#v, want %#v", what, name, got[name], expected)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(want)) {
		if _, ok := got[name]; !ok {
			t.Errorf("%s: %q is missing", what, name)
		}
	}
}

type gatedJob struct {
	base          map[string]string
	first, second runnerv1.Completion
	made, given   Workspace
}

func throughAGate(t *testing.T, bare, work string) gatedJob {
	t.Helper()
	clean := t.TempDir()
	runTestGit(t, clean, "clone", "--quiet", bare, ".")
	steps := func(work string) []runnerv1.Step {
		return []runnerv1.Step{
			{Name: "checkout", Run: checkoutScript(bare)},
			{Name: "work", Run: "set -e\n" + work},
			{Name: "approve", Gate: &runnerv1.Gate{Message: "Go on?"}},
			{Name: "next", Run: `true`},
		}
	}
	job := gatedJob{base: asTheGateShows(filesIn(t, clean))}
	job.first, job.made = run(t, stepsRequest(steps(work)...))
	if job.first.State != StateWaiting {
		return job
	}
	resumed := stepsRequest(steps("exit 99")...)
	resumed.ResumeFromStep, resumed.Checkpoint = "next", job.first.Checkpoint
	job.second, job.given = run(t, resumed)
	return job
}

func quoted(message string) string { return "'" + strings.ReplaceAll(message, "'", `'\''`) + "'" }

func (job gatedJob) check(t *testing.T) {
	t.Helper()
	shown := shownAtTheGate(t, job.base, job.first.Checkpoint)
	checkSameFiles(t, "the next step, against the gate", asTheGateShows(filesIn(t, job.given.Directory)), shown)
}

func (job gatedJob) mustGoOn(t *testing.T) {
	t.Helper()
	if job.first.State != StateWaiting || job.second.State != StateSucceeded {
		t.Fatalf("the run to the gate = %s %q, the run after it = %s %q", job.first.State, job.first.Error, job.second.State, job.second.Error)
	}
}

func commitWith(message string) string {
	return "git add -A\ngit commit --quiet --cleanup=verbatim -m " + quoted(message) + "\n"
}

const (
	otherFile = "diff --git a/other.txt b/other.txt\nnew file mode 100644\n--- /dev/null\n+++ b/other.txt\n@@ -0,0 +1 @@\n+other\n"
	otherLine = "diff --git a/lines.txt b/lines.txt\n--- a/lines.txt\n+++ b/lines.txt\n@@ -9,2 +9,2 @@\n nine\n-ten\n+TEN\n"
	otherMail = "From: a <a@example.test>\nSubject: [PATCH] Other\n\n---\n" + otherFile + "-- \n2\n"
	mailStart = "From 1a2b3c4d5e6f7a8b9c0d1a2b3c4d5e6f7a8b9c0d Mon Sep 17 00:00:00 2001\n"
	editLines = "sed 's/^two$/2/' lines.txt > t && mv t lines.txt\n"
	addFile   = "mkdir -p x && echo a > x/new.txt\n"
)

func TestTheNextStepGetsTheTreeThatTheGateShows(t *testing.T) {
	commit := commitWith("Change")
	for name, work := range map[string]string{
		"a message that names another file":  editLines + commitWith("Edit\n\nSee:\n\n"+otherFile),
		"a message that names the same file": editLines + commitWith("Edit\n\nSee:\n\n"+otherLine),
		"a message with an index line":       editLines + commitWith("Edit\n\nIndex: other.txt\n--- /dev/null\n+++ b/other.txt\n@@ -0,0 +1 @@\n+other\n"),
		"a message with a line of dashes":    editLines + commitWith("Edit\n\nNotes\n---\n"+otherFile),
		"a message with a mail":              editLines + commitWith("Edit\n\n"+mailStart+otherMail),
		"a message with a scissors line":     editLines + commitWith("Edit\n\nabove\n-- >8 --\nbelow\n"),
		"a message with a From line":         editLines + commitWith("Edit\n\nFrom here on it is different.\n"),
		"a merge": "git switch --quiet -c side\necho side > side.txt\n" + commitWith("Side\n\n"+otherFile) +
			"git switch --quiet -\n" + editLines + commit + "git merge --quiet --no-ff -m Merge side\n",
		"a commit that undoes another": editLines + commit + "git revert --no-edit HEAD\necho x > kept.txt\n" + commit,

		"a rename":                    "git mv docs/guide.md docs/new.md\n" + commit,
		"a rename with an edit":       "git mv lines.txt moved.txt\nsed 's/^two$/2/' moved.txt > t && mv t moved.txt\n" + commit,
		"a copy":                      "git config diff.renames copies\ncp lines.txt copy.txt\necho eleven >> copy.txt\necho end >> lines.txt\n" + commit,
		"a copy that is uncommitted":  "git config diff.renames copies\ncp lines.txt copy.txt\necho eleven >> copy.txt\necho end >> lines.txt\n",
		"a link":                      "ln -s docs/guide.md link\n" + commit,
		"a file that becomes a link":  "rm lines.txt\nln -s dos.txt lines.txt\n" + commit,
		"a binary file":               "printf '\\000\\001' > a.bin\n" + commit,
		"an empty file":               ": > empty\n" + commit,
		"names that Git quotes":       "mkdir 'é b' && echo c > 'é b/x.txt'\necho a > 'a \"q\".txt'\necho b > 'tab\there.txt'\nprintf d > 'new\nline.txt'\n" + commit,
		"uncommitted names in quotes": "echo a > 'a \"q\".txt'\necho b > 'tab\there.txt'\nprintf d > 'new\nline.txt'\n",
		"no newline at the end":       "printf 'a' > s.txt\nprintf 'one' > lines.txt\n" + commit,
		"spaces and empty lines":      "printf 'a  \\n\\n\\n' > s.txt\n" + commit,
		"lines that look like a mail": "printf -- '-- a\\n---\\n" + strings.TrimSpace(mailStart) + "\\n' > s.txt\n" + commit,

		"a prefix setting, uncommitted":     "git config diff.noprefix true\n" + addFile,
		"a prefix setting for commits":      "git config format.noprefix true\n" + addFile + commit,
		"a source prefix":                   "git config diff.srcPrefix q/\n" + addFile + commit,
		"mnemonic prefixes, uncommitted":    "git config diff.mnemonicPrefix true\n" + addFile,
		"a color setting, uncommitted":      "git config color.ui always\n" + addFile,
		"a context setting":                 "git config diff.context 0\n" + editLines + commit,
		"attributes outside the repository": "echo '* -diff' > .git/info/attributes\n" + addFile + commit,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			job := throughAGate(t, gateRemote(t), work)
			job.mustGoOn(t)
			job.check(t)
			checkSameFiles(t, "the next step, against the step before the gate", filesIn(t, job.given.Directory), filesIn(t, job.made.Directory))
		})
	}
}

func TestAFileKeepsItsLineEndingsThroughAGate(t *testing.T) {
	for name, work := range map[string]string{
		"an edit":       "printf 'one\\r\\n2\\r\\nthree\\r\\n' > dos.txt\n" + commitWith("Edit"),
		"a new file":    "printf 'a\\r\\nb\\r\\n' > new.txt\n" + commitWith("Add"),
		"mixed endings": "printf 'a\\r\\nb\\n' > new.txt\n" + commitWith("Add"),
		"to LF":         "printf 'one\\ntwo\\nthree\\n' > dos.txt\n" + commitWith("Edit"),
		"not committed": "printf 'one\\r\\n2\\r\\nthree\\r\\n' > dos.txt\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			job := throughAGate(t, gateRemote(t), work)
			job.mustGoOn(t)
			checkSameFiles(t, "the next step, against the step before the gate", filesIn(t, job.given.Directory), filesIn(t, job.made.Directory))
		})
	}
}

func TestTheNextStepGetsTheCommitsThatTheJobMade(t *testing.T) {
	for name, message := range map[string]string{
		"a plain message":        "Edit\n\nBody\n\nCo-Authored-By: a <a@example.test>\n",
		"names in the body":      "Edit\n\nFrom: Owner <owner@example.test>\nSubject: Another subject\n\nBody\n",
		"a tag in the subject":   "[config] Edit\n\nBody\n",
		"a subject of two lines": "Edit\nthe lines\n\nBody\n",
		"a line of dashes":       "Edit\n\nBody\n---\nMore\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			job := throughAGate(t, gateRemote(t), editLines+commitWith(message))
			job.mustGoOn(t)
			commits := func(workspace Workspace) string {
				return runTestGit(t, workspace.Directory, "log", "--format=%an <%ae> %aI%n%B", "origin/HEAD..HEAD")
			}
			if given, made := commits(job.given), commits(job.made); given != made {
				t.Fatalf("the next step got the commit\n%s\nwant\n%s", given, made)
			}
		})
	}
}

func TestNoStepGetsAFileThatItsGateDidNotShow(t *testing.T) {
	save := func(patch string) string { return "printf '%s' " + quoted(patch) + " > \"$TSUNE_DIR/change.patch\"\n" }
	onOpen := "git reset --quiet --hard origin/open\ngit update-ref %s origin/open\n" + editLines + commitWith("Edit")
	for name, work := range map[string]string{
		"a saved patch":                     editLines + commitWith("Edit") + save(otherMail),
		"a saved patch with another date":   editLines + commitWith("Edit") + save(strings.Replace(mailStart, "Mon Sep 17", "Tue Sep 18", 1)+otherMail),
		"a saved patch and a pushed branch": editLines + commitWith("Edit") + "git push --quiet origin HEAD:$TSUNE_BRANCH\ngit update-ref -d refs/remotes/origin/$TSUNE_BRANCH\n" + save(mailStart+otherMail),
		"another base branch":               strings.Replace(onOpen, "%s", "refs/remotes/origin/main", 1),
		"another start of the job's branch": strings.Replace(onOpen, "%s", "refs/remotes/origin/$TSUNE_BRANCH", 1),
		"a base that only the job has":      "echo x > other.txt\n" + commitWith("Other") + "git update-ref refs/remotes/origin/main HEAD\n" + editLines + commitWith("Edit"),
		"a header setting":                  "git config format.headers 'Content-Transfer-Encoding: base64'\n" + addFile + commitWith("Add"),
		"an encoding setting":               "git config i18n.logOutputEncoding UTF-16\n" + addFile + commitWith("Add"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bare := gateRemote(t)
			open := t.TempDir()
			runTestGit(t, open, "clone", "--quiet", bare, ".")
			runTestShell(t, open, "git switch --quiet -c open\necho open > open.txt\ngit add .\ngit commit --quiet -m Open\ngit push --quiet origin open")
			job := throughAGate(t, bare, work)
			// To stop is right too, because no step has a reason to write this.
			if job.first.State == StateFailed && job.first.FailedStep == "approve" || job.second.State == StateFailed && job.second.FailedStep == "next" {
				return
			}
			job.mustGoOn(t)
			job.check(t)
		})
	}
}

func TestAGateShowsWhatTheJobAlreadyPushed(t *testing.T) {
	job := throughAGate(t, gateRemote(t), editLines+commitWith("Edit")+"git push --quiet origin HEAD:$TSUNE_BRANCH\n")
	job.mustGoOn(t)
	job.check(t)
}

func TestNoStepStartsOnATreeThatTheGateDidNotSave(t *testing.T) {
	for name, change := range map[string]func(*runnerv1.Checkpoint){
		"commits": func(checkpoint *runnerv1.Checkpoint) {
			checkpoint.Patch = bytes.Replace(checkpoint.Patch, []byte("\n+2\n"), []byte("\n+3\n"), 1)
		},
		"uncommitted": func(checkpoint *runnerv1.Checkpoint) {
			checkpoint.Worktree = bytes.Replace(checkpoint.Worktree, []byte("\n+a\n"), []byte("\n+b\n"), 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bare := gateRemote(t)
			job := throughAGate(t, bare, editLines+commitWith("Edit")+addFile)
			job.mustGoOn(t)
			before := job.first.Checkpoint.SizeBytes()
			saved := *job.first.Checkpoint
			change(&saved)
			if bytes.Equal(saved.Patch, job.first.Checkpoint.Patch) && bytes.Equal(saved.Worktree, job.first.Checkpoint.Worktree) || saved.SizeBytes() != before {
				t.Fatal("the test changed nothing in the checkpoint")
			}
			resumed := stepsRequest(runnerv1.Step{Name: "checkout", Run: checkoutScript(bare)}, runnerv1.Step{Name: "next", Run: `echo started > "$TSUNE_DIR/result.md"`})
			resumed.ResumeFromStep, resumed.Checkpoint = "next", &saved
			if result, _ := run(t, resumed); result.State != StateFailed || !strings.Contains(result.Error, "restore checkpoint") || result.Report != nil {
				t.Fatalf("the run = %s %q with report %+v, want it to stop at the checkpoint", result.State, result.Error, result.Report)
			}
		})
	}
}
