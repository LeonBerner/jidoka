package runner

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

func pathsShown(checkpoint *runnerv1.Checkpoint) []string {
	change := contract.ReadCheckpoint(checkpoint)
	var paths []string
	for _, commit := range change.Commits {
		for _, file := range commit.Files {
			paths = append(paths, file.Path)
		}
	}
	for _, file := range change.Uncommitted {
		paths = append(paths, file.Path)
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

func TestTheBaseOfAGateIsTheBranchOnOrigin(t *testing.T) {
	const (
		open     = "git add -A && git commit -qm Base && git push -q origin main && git switch -q -c work && echo open > open.txt && git add . && git commit -qm Open && git push -q origin work && "
		back     = " && git switch -q main && echo n > n"
		checkout = `git clone --quiet "$REMOTE" . && git switch --quiet work`
	)
	repos := map[string]gateRepository{}
	for _, name := range []string{"origin/main", "origin/HEAD"} {
		repos["a tag "+name+" on the forge"] = gateRepository{base: open + "git tag " + name + " && git push -q origin refs/tags/" + name + back, checkout: checkout}
		repos["a tag "+name+" in the workspace"] = gateRepository{base: open + "true" + back, checkout: checkout + " && git tag " + name}
		repos["a branch "+name+" in the workspace"] = gateRepository{base: open + "true" + back, checkout: checkout + " && git update-ref refs/heads/" + name + " HEAD"}
		repos["a tag "+name+" of a later step"] = gateRepository{base: open + "true" + back, checkout: checkout, work: "git tag " + name + "\n"}
	}
	for name, repo := range repos {
		for _, branch := range []string{"main", ""} {
			t.Run(name+", base branch "+quoted(branch), func(t *testing.T) {
				t.Parallel()
				bare := seedRemote(t, "", repo.base)
				request := stepsRequest(repo.steps(bare, repo.work+"echo x > x\n"+commitAll)...)
				request.BaseBranch = branch
				first, _ := run(t, request)
				if first.State != StateWaiting {
					t.Fatalf("the run to the gate = %s %q", first.State, first.Error)
				}
				if shown := pathsShown(first.Checkpoint); !slices.Equal(shown, []string{"open.txt", "x"}) {
					t.Errorf("the gate shows %q, want each file that main does not have", shown)
				}
			})
		}
	}
}

func TestTheNextStepGetsNoSubmoduleFileThatTheGateDidNotShow(t *testing.T) {
	const (
		add   = "git -c protocol.file.allow=always submodule --quiet add 'file://$MODULE' "
		take  = `git clone --quiet "$REMOTE" . && (git switch --quiet "$TSUNE_BRANCH" 2>/dev/null || git switch --quiet -c "$TSUNE_BRANCH")`
		fill  = take + ` && git -c protocol.file.allow=always submodule --quiet update --init --recursive`
		start = "start=$(git rev-parse HEAD)\n"
		push  = "git push -q origin \"HEAD:$TSUNE_BRANCH\"\n"
		undo  = "git reset -q --hard \"$start\"\n"
		later = "(cd lib && git -c protocol.file.allow=always fetch -q origin later && git switch -q --detach FETCH_HEAD)\n"
	)
	for name, test := range map[string]struct {
		gateRepository
		folder string
	}{
		"a new submodule on the pushed branch": {gateRepository{
			work: start + add + "lib\ngit commit -qm Pushed\n" + push + undo + "rm -rf lib\necho x > x\n" + commitAll,
		}, "lib"},
		"a new submodule in a folder of the change": {gateRepository{
			work: start + add + "a/lib\ngit commit -qm Pushed\n" + push + undo + "rm -rf a\nmkdir a && echo x > a/x\n" + commitAll,
		}, "a/lib"},
		"a submodule at another commit on the pushed branch": {gateRepository{
			base: add + "lib",
			work: start + later + "git commit -qam Pushed\n" + push + undo + "echo x > x\ngit add x && git commit -qm Change\n",
		}, "lib"},
		"a submodule that the change moves": {gateRepository{
			base: add + "lib",
			work: later + "git commit -qam Move\n",
		}, "lib"},
		"a submodule that the change removes": {gateRepository{
			base: add + "lib",
			work: "git rm -q lib\ngit commit -qm Remove\n",
		}, "lib"},
		"a submodule that the checkout fills at another commit": {gateRepository{
			base:     add + "lib",
			checkout: fill + " --remote",
			work:     start + "git config -f .gitmodules submodule.lib.branch later\ngit commit -qam Pushed\n" + push + undo + "echo x > x\ngit add x && git commit -qm Change\n",
		}, "lib"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			module := seedRemote(t, "", "")
			runTestShell(t, t.TempDir(), "git clone -q '"+module+"' . && git switch -q -c later && echo later > later.txt && git add . && git commit -qm Later && git push -q origin later")
			at := func(script string) string { return strings.ReplaceAll(script, "$MODULE", module) }
			bare := seedRemote(t, "", at(test.base))
			repo := gateRepository{checkout: cmp.Or(test.checkout, fill)}
			first, _ := run(t, stepsRequest(repo.steps(bare, at(test.work))...))
			if first.State != StateWaiting {
				t.Fatalf("the run to the gate = %s %q", first.State, first.Error)
			}
			second, given := run(t, resumeAt(repo.steps(bare, "exit 99"), first.Checkpoint))
			if second.State != StateSucceeded {
				t.Fatalf("the run after the gate = %s %q", second.State, second.Error)
			}
			for file := range filesIn(t, given.Directory) {
				if strings.HasPrefix(file, test.folder+"/") {
					t.Errorf("the next step gets %q, and the gate showed only %q", file, pathsShown(first.Checkpoint))
				}
			}
		})
	}
}

func TestAFolderInPlaceOfASubmoduleHasOnlyTheFilesOfTheChange(t *testing.T) {
	module := seedRemote(t, "", "")
	bare := seedRemote(t, "", "git -c protocol.file.allow=always submodule --quiet add 'file://"+module+"' lib")
	repo := gateRepository{checkout: `git clone --quiet "$REMOTE" . && git switch --quiet -c "$TSUNE_BRANCH" && git -c protocol.file.allow=always submodule --quiet update --init`}
	first, made := run(t, stepsRequest(repo.steps(bare, "git rm -q lib\nmkdir -p lib && echo x > lib/x\n"+commitAll)...))
	if first.State != StateWaiting {
		t.Fatalf("the run to the gate = %s %q", first.State, first.Error)
	}
	second, given := run(t, resumeAt(repo.steps(bare, "exit 99"), first.Checkpoint))
	if second.State != StateSucceeded {
		t.Fatalf("the run after the gate = %s %q", second.State, second.Error)
	}
	checkSameFiles(t, "the next step", filesIn(t, given.Directory), filesIn(t, made.Directory))
}

func TestWhatTheCheckoutFilledOnPurposeStaysAfterTheGate(t *testing.T) {
	module := seedRemote(t, "", "")
	for name, repo := range map[string]gateRepository{
		"a submodule that the change leaves alone": {
			base:     "git -c protocol.file.allow=always submodule --quiet add 'file://" + module + "' lib",
			checkout: `git clone --quiet "$REMOTE" . && git switch --quiet -c "$TSUNE_BRANCH" && git -c protocol.file.allow=always submodule --quiet update --init`,
		},
		"a repository that the checkout cloned": {
			checkout: `git clone --quiet "$REMOTE" . && git switch --quiet -c "$TSUNE_BRANCH" && git clone --quiet 'file://` + module + `' lib`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bare := seedRemote(t, "", repo.base)
			first, _ := run(t, stepsRequest(repo.steps(bare, "echo x > x\ngit add x && git commit -qm Change\n")...))
			if first.State != StateWaiting {
				t.Fatalf("the run to the gate = %s %q", first.State, first.Error)
			}
			second, given := run(t, resumeAt(repo.steps(bare, "exit 99"), first.Checkpoint))
			if second.State != StateSucceeded {
				t.Fatalf("the run after the gate = %s %q", second.State, second.Error)
			}
			for _, name := range []string{"lib/README.md", "lib/.git"} {
				if _, err := os.Stat(filepath.Join(given.Directory, name)); err != nil {
					t.Error(err)
				}
			}
		})
	}
}

func TestARestoreLeavesFilesOutsideTheWorkspaceAlone(t *testing.T) {
	module, outside := seedRemote(t, "", ""), t.TempDir()
	runTestShell(t, outside, "mkdir lib && echo keep > lib/keep")
	bare := seedRemote(t, "", "")
	repo := gateRepository{checkout: `git clone --quiet "$REMOTE" . && (git switch --quiet "$TSUNE_BRANCH" 2>/dev/null || git switch --quiet -c "$TSUNE_BRANCH") && git -c protocol.file.allow=always submodule --quiet update --init`}
	work := "start=$(git rev-parse HEAD)\ngit -c protocol.file.allow=always submodule --quiet add 'file://" + module + "' a/lib\ngit commit -qm Pushed\ngit push -q origin \"HEAD:$TSUNE_BRANCH\"\ngit reset -q --hard \"$start\"\nrm -rf a\nln -s '" + outside + "' a\n" + commitAll
	first, _ := run(t, stepsRequest(repo.steps(bare, work)...))
	if first.State != StateWaiting {
		t.Fatalf("the run to the gate = %s %q", first.State, first.Error)
	}
	if second, _ := run(t, resumeAt(repo.steps(bare, "exit 99"), first.Checkpoint)); second.State != StateSucceeded {
		t.Fatalf("the run after the gate = %s %q", second.State, second.Error)
	}
	checkSameFiles(t, "the folder outside", filesIn(t, outside), map[string]fileOnDisk{"lib/keep": {body: "keep\n"}})
}
