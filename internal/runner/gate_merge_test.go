package runner

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

func againstParents(commit contract.CommitChange) []contract.ParentChange {
	if len(commit.Parents) > 0 {
		return commit.Parents
	}
	return []contract.ParentChange{{Files: commit.Files}}
}

func treeAt(t *testing.T, repository, commit string) map[string]string {
	t.Helper()
	directory := t.TempDir()
	runTestShell(t, repository, "git archive "+commit+" | tar -x -C '"+directory+"'")
	return asTheGateShows(filesIn(t, directory))
}

func checkEachParent(t *testing.T, repository string, checkpoint *runnerv1.Checkpoint) {
	t.Helper()
	change := contract.ReadCheckpoint(checkpoint)
	if len(change.Commits) == 0 {
		t.Fatal("the gate shows no commit")
	}
	for _, commit := range change.Commits {
		parents := strings.Fields(runTestGit(t, repository, "show", "-s", "--format=%P", commit.SHA))
		shown := againstParents(commit)
		if len(shown) != max(len(parents), 1) {
			t.Errorf("the gate shows %q against %d of its %d parents", commit.Subject, len(shown), len(parents))
			continue
		}
		for index, parent := range parents {
			if len(parents) > 1 && shown[index].SHA != parent {
				t.Errorf("the gate shows %q against %q, want its parent %s", commit.Subject, shown[index].SHA, parent)
			}
			tree := treeAt(t, repository, parent)
			applyShown(t, tree, shown[index].Files)
			checkSameFiles(t, commit.Subject+" against parent "+parent[:7], tree, treeAt(t, repository, commit.SHA))
		}
	}
	tree := treeAt(t, repository, checkpoint.HeadSHA)
	applyShown(t, tree, change.Uncommitted)
	checkSameFiles(t, "the uncommitted changes", tree, asTheGateShows(filesIn(t, repository)))
}

const (
	twoCommitsOnMain = "echo one > main.txt && git add -A && git commit -qm First && echo two > main.txt && echo new > new.txt"
	newerMain        = "git clone -q \"$(git remote get-url origin)\" \"$TSUNE_DIR/up\"\n(cd \"$TSUNE_DIR/up\" && %s && git add . && git commit -qm Newer && git push -q origin main)\nrm -rf \"$TSUNE_DIR/up\"\n"
	pullMain         = "git pull -q --no-rebase --no-edit origin main\n"
	twoBranches      = "for b in one two; do git switch -q -c $b origin/main; echo $b > $b.txt; git add .; git commit -qm $b; done\ngit switch -q \"$TSUNE_BRANCH\"\necho m > m.txt\n" + commitAll
)

func onNewerMain(change string) string { return strings.Replace(newerMain, "%s", change, 1) }

func TestAGateShowsAMergeAgainstEachOfItsParents(t *testing.T) {
	for name, repo := range map[string]gateRepository{
		"a merge that keeps only its own side": {
			base: twoCommitsOnMain,
			work: "git reset -q --hard origin/main~1\necho x > x\n" + commitAll + "git merge -q -s ours -m Merge origin/main\n",
		},
		"a merge whose first parent is an older main": {
			base: twoCommitsOnMain,
			work: "git reset -q --hard $(git commit-tree 'origin/main~1^{tree}' -p origin/main~1 -p origin/main -m Merge)\n",
		},
		"a merge of three parents":                              {work: twoBranches + "git merge -q -m Octopus one two\n"},
		"a merge of three parents that keeps only its own side": {work: twoBranches + "git merge -q -s ours -m Octopus one two\n"},
		"a merge of a newer main":                               {work: onNewerMain("echo n > n.txt") + "echo mine > mine.txt\n" + commitAll + pullMain + "echo y > y.txt\n"},
		"a merge with an edit of its own": {
			work: "git switch -q -c side\necho side > side.txt\n" + commitAll + "git switch -q -\necho m > m.txt\n" + commitAll + "git merge -q --no-ff --no-commit side\necho edit >> lines.txt\ngit commit -qam Merge\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bare := seedRemote(t, "", repo.base)
			first, made := run(t, stepsRequest(repo.steps(bare, repo.work)...))
			if first.State != StateWaiting {
				t.Fatalf("the run to the gate = %s %q", first.State, first.Error)
			}
			checkEachParent(t, made.Directory, first.Checkpoint)
			second, given := run(t, resumeAt(repo.steps(bare, "exit 99"), first.Checkpoint))
			if second.State != StateSucceeded {
				t.Fatalf("the run after the gate = %s %q", second.State, second.Error)
			}
			checkSameFiles(t, "the next step", filesIn(t, given.Directory), filesIn(t, made.Directory))
			if got := runTestGit(t, given.Directory, "rev-parse", "HEAD"); got != first.Checkpoint.HeadSHA {
				t.Errorf("the next step starts at %s, want %s", got, first.Checkpoint.HeadSHA)
			}
		})
	}
}

func TestAChangeThatIsTooLargeSaysWhatToDo(t *testing.T) {
	bare := seedRemote(t, "", "")
	result, _ := run(t, stepsRequest(gateRepository{}.steps(bare, onNewerMain("seq 1 900000 > large.txt")+"echo x > x\n"+commitAll+pullMain)...))
	if result.State != StateFailed || !strings.Contains(result.Error, "maximum size") || !strings.Contains(result.Error, "checkout") {
		t.Fatalf("the run = %s %q, want it to say that the merge belongs in the checkout step", result.State, result.Error)
	}
}

func TestARestoreRefusesAFileThatTheGateDoesNotShow(t *testing.T) {
	bare := seedRemote(t, "", "")
	repo := gateRepository{}
	first, _ := run(t, stepsRequest(repo.steps(bare, "echo a > a.txt\necho b > b.txt\n"+commitAll)...))
	if first.State != StateWaiting {
		t.Fatalf("the run to the gate = %s %q", first.State, first.Error)
	}
	saved := *first.Checkpoint
	before, file, found := bytes.Cut(saved.Patch, []byte("diff --git a/b.txt b/b.txt\n"))
	_, hunk, cut := bytes.Cut(file, []byte("--- /dev/null\n"))
	if !found || !cut {
		t.Fatalf("the saved change has no b.txt:\n%s", saved.Patch)
	}
	saved.Patch = slices.Concat(before, []byte("--- /dev/null\n"), hunk)
	for _, commit := range contract.ReadCheckpoint(&saved).Commits {
		if slices.ContainsFunc(commit.Files, func(file contract.FileChange) bool { return file.Path == "b.txt" }) {
			t.Fatal("the gate shows b.txt, and this test needs a form that it does not show")
		}
	}
	result, _ := run(t, resumeAt(repo.steps(bare, "exit 99"), &saved))
	if result.State != StateFailed || !strings.Contains(result.Error, "b.txt") {
		t.Fatalf("the run = %s %q, want it to name the file that the gate does not show", result.State, result.Error)
	}
}

func TestAGateChecksTheIDOfEachCommitOfItsBase(t *testing.T) {
	bare := seedRemote(t, "", twoCommitsOnMain)
	work := `for pack in .git/objects/pack/*.pack; do [ -f "$pack" ] || continue; mv "$pack" "$TSUNE_DIR/pack"; rm -f .git/objects/pack/*; git unpack-objects -q < "$TSUNE_DIR/pack"; done
base=$(git rev-parse origin/main)
git reset -q --hard origin/main~1
echo other > other.txt
` + commitAll + `git push -q origin HEAD:refs/heads/other
other=$(git cat-file commit "$base" | sed "s/^parent .*/parent $(git rev-parse HEAD)/" | git hash-object -t commit -w --stdin)
object() { echo ".git/objects/$(echo "$1" | cut -c1-2)/$(echo "$1" | cut -c3-)"; }
cp -f "$(object "$other")" "$(object "$base")"
echo x > x
` + commitAll
	repo := gateRepository{}
	first, _ := run(t, stepsRequest(repo.steps(bare, work)...))
	if first.State != StateFailed || first.FailedStep != "approve" || !strings.Contains(first.Error, "another ID") {
		var shown []string
		if first.Checkpoint != nil {
			for _, commit := range contract.ReadCheckpoint(first.Checkpoint).Commits {
				for _, file := range commit.Files {
					shown = append(shown, file.Path)
				}
			}
		}
		second, given := run(t, resumeAt(repo.steps(bare, "exit 99"), first.Checkpoint))
		t.Fatalf("the run to the gate = %s %q; the gate shows %q, and the next step (%s) gets %q", first.State, first.Error, shown, second.State, slices.Sorted(maps.Keys(filesIn(t, given.Directory))))
	}
}

func TestAGateNamesTheParentOnTheBaseBranch(t *testing.T) {
	const early = "git switch -q -c early main~1 && echo e > e.txt && git add . && git commit -qm Early && git push -q origin early && git switch -q main"
	for name, test := range map[string]struct {
		work string
		want []string
	}{
		"a merge of main":                      {"git merge -q --no-edit origin/main\n", []string{"", "main"}},
		"a merge that keeps nothing of main":   {"git merge -q -s ours -m Merge origin/main\n", []string{"", "main"}},
		"a merge into main":                    {"git switch -q --detach origin/main\ngit merge -q --no-ff --no-edit origin/early\n", []string{"main", ""}},
		"a commit that a step says is on main": {"git switch -q -c side\necho s > side.txt\n" + commitAll + "git update-ref refs/remotes/origin/main HEAD\ngit switch -q -\necho m > m.txt\n" + commitAll + "git merge -q --no-edit side\n", []string{"", ""}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bare := seedRemote(t, "", twoCommitsOnMain+" && git add . && git commit -qm Second && "+early+" && echo three > main.txt")
			repo := gateRepository{checkout: `git clone --quiet "$REMOTE" . && git switch --quiet -c "$TSUNE_BRANCH" origin/early`}
			first, _ := run(t, stepsRequest(repo.steps(bare, test.work)...))
			if first.State != StateWaiting {
				t.Fatalf("the run to the gate = %s %q", first.State, first.Error)
			}
			var got []string
			for _, commit := range contract.ReadCheckpoint(first.Checkpoint).Commits {
				for _, parent := range commit.Parents {
					got = append(got, parent.BaseBranch)
				}
			}
			if !slices.Equal(got, test.want) {
				t.Errorf("the parents are on the base branches %q, want %q", got, test.want)
			}
		})
	}
}
